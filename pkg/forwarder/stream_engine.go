package forwarder

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pires/go-proxyproto"
	"github.com/sirupsen/logrus"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

const defaultProxyHeaderTimeout = 3 * time.Second

// StreamEngineConfig is immutable once its engine accepts work. The engine owns
// accepted business connections, while its caller owns listening/dispatch.
type StreamEngineConfig struct {
	RuleID              uint
	TargetAddr          string
	Dialer              DialFunc
	Policy              *RulePolicy
	LoadBalancer        *LoadBalancer
	AcceptProxyProtocol int
	TrustedProxyCIDRs   []netip.Prefix
	ProxyHeaderTimeout  time.Duration
	ProxyProtocol       int
	PendingPeer         string
}

// StreamEngine owns TCP admission, establishment, counted relay and real
// reclamation. It neither binds a listener nor owns a physical tunnel pool.
type StreamEngine struct {
	ruleID              uint
	targetAddr          string
	dialerFunc          DialFunc
	ctx                 context.Context
	cancel              context.CancelFunc
	closed              atomic.Bool
	started             atomic.Bool
	mu                  sync.Mutex
	connections         map[net.Conn]struct{}
	wg                  sync.WaitGroup
	closeOnce           sync.Once
	activeClients       atomic.Int64
	processTCP          *resource.TCPWorkBudget
	pendingBudget       *resource.PendingBudget
	pendingPeer         string
	policy              *RulePolicy
	lb                  *LoadBalancer
	acceptProxyProtocol int
	trustedProxyCIDRs   []netip.Prefix
	proxyHeaderTimeout  time.Duration
	proxyProtocol       int
}

func parseTrustedProxyCIDRs(raw string) []netip.Prefix {
	var prefixes []netip.Prefix
	for _, token := range strings.Split(raw, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(token); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(token); err == nil {
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return prefixes
}

func NewStreamEngine(cfg StreamEngineConfig) *StreamEngine {
	lb := cfg.LoadBalancer
	if lb == nil && cfg.TargetAddr != "" {
		lb = NewLoadBalancer("random", []string{cfg.TargetAddr})
	}
	policy := cfg.Policy
	if policy == nil {
		policy = NewRulePolicy(0, 0, 0, nil)
	}
	trusted := append([]netip.Prefix(nil), cfg.TrustedProxyCIDRs...)
	if len(trusted) == 0 {
		if env := strings.TrimSpace(os.Getenv("HYPERRELAY_TRUSTED_PROXY_CIDRS")); env != "" {
			trusted = parseTrustedProxyCIDRs(env)
		}
	}
	headerTimeout := cfg.ProxyHeaderTimeout
	if headerTimeout <= 0 {
		headerTimeout = defaultProxyHeaderTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &StreamEngine{
		ruleID: cfg.RuleID, targetAddr: cfg.TargetAddr, dialerFunc: cfg.Dialer,
		ctx: ctx, cancel: cancel, connections: make(map[net.Conn]struct{}),
		processTCP: resource.ProcessTCP(), pendingBudget: resource.ProcessPending(),
		pendingPeer: cfg.PendingPeer, policy: policy, lb: lb,
		acceptProxyProtocol: cfg.AcceptProxyProtocol,
		trustedProxyCIDRs:   trusted,
		proxyHeaderTimeout:  headerTimeout,
		proxyProtocol:       cfg.ProxyProtocol,
	}
}

// Admit always takes ownership of conn, including rejection. Registration and
// the work join happen under the same short gate as StopAdmission, so Close
// cannot miss an admission between index insertion and worker launch.
func (e *StreamEngine) Admit(conn net.Conn, onTraffic func(uint, uint64)) bool {
	e.mu.Lock()
	if e.closed.Load() {
		e.mu.Unlock()
		_ = conn.Close()
		return false
	}
	e.started.Store(true)
	e.connections[conn] = struct{}{}
	e.wg.Add(1)
	e.mu.Unlock()
	e.activeClients.Add(1)
	reject := func(owned *resource.Lease) {
		_ = conn.Close()
		e.untrack(conn)
		owned.Release()
		e.activeClients.Add(-1)
		e.wg.Done()
	}
	var admission *resource.Lease
	var denied int
	policyAcquired := e.acceptProxyProtocol != 1
	if policyAcquired {
		admission, denied = resource.Acquire(resource.Reservation{Acquire: e.processTCP.TryAcquire, Release: e.processTCP.Release}, e.policy.admission(conn.RemoteAddr()))
	} else {
		admission, denied = resource.Acquire(resource.Reservation{Acquire: e.processTCP.TryAcquire, Release: e.processTCP.Release})
	}
	if denied >= 0 {
		if denied == 0 {
			e.processTCP.ReportRejection()
		}
		reject(nil)
		return false
	}
	pending, err := e.pendingBudget.Begin(e.ruleID)
	if err != nil {
		e.pendingBudget.ReportRejection(err)
		reject(admission)
		return false
	}
	go func() { defer e.wg.Done(); e.handleConn(conn, onTraffic, admission, pending, policyAcquired) }()
	return true
}

func (e *StreamEngine) track(conn net.Conn) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed.Load() {
		return false
	}
	e.connections[conn] = struct{}{}
	return true
}

func (e *StreamEngine) untrack(conn net.Conn) {
	e.mu.Lock()
	delete(e.connections, conn)
	e.mu.Unlock()
}

func (e *StreamEngine) isTrustedProxySource(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	var ip netip.Addr
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp != nil && tcp.IP != nil {
		ip, _ = netip.AddrFromSlice(tcp.IP)
	} else if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		ip, _ = netip.ParseAddr(host)
	}
	ip = ip.Unmap()
	if !ip.IsValid() {
		return false
	}
	if len(e.trustedProxyCIDRs) > 0 {
		for _, prefix := range e.trustedProxyCIDRs {
			if prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

func validTCPAddr(addr net.Addr) *net.TCPAddr {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp == nil || tcp.IP == nil || tcp.IP.IsUnspecified() || tcp.Port <= 0 || tcp.Port > 65535 {
		return nil
	}
	return tcp
}

func parseNumericTCPAddr(raw string) *net.TCPAddr {
	host, portStr, err := net.SplitHostPort(raw)
	if err != nil {
		return nil
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		return nil
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil
	}
	return &net.TCPAddr{IP: ip.AsSlice(), Port: port}
}

func toTCPAddr(addr net.Addr, fallback string) net.Addr {
	if tcp := validTCPAddr(addr); tcp != nil {
		return tcp
	}
	if addr != nil {
		if parsed := parseNumericTCPAddr(addr.String()); parsed != nil {
			return parsed
		}
	}
	if fallback != "" {
		if parsed := parseNumericTCPAddr(fallback); parsed != nil {
			return parsed
		}
	}
	return nil
}

func (e *StreamEngine) handleConn(clientConn net.Conn, onTraffic func(ruleID uint, delta uint64), admission *resource.Lease, pending *resource.Pending, policyAcquired bool) {
	rawClient := clientConn
	defer e.activeClients.Add(-1)
	defer admission.Release()
	defer pending.End()
	defer e.untrack(rawClient)
	defer rawClient.Close()

	if e.acceptProxyProtocol == 1 {
		if !e.isTrustedProxySource(rawClient.RemoteAddr()) {
			logrus.Debugf("[TCP] 规则 #%d 拒绝来自非可信源 %v 的 Proxy Protocol 连接", e.ruleID, rawClient.RemoteAddr())
			return
		}
		pconn := proxyproto.NewConn(rawClient, proxyproto.SetReadHeaderTimeout(e.proxyHeaderTimeout))
		if pconn.ProxyHeader() == nil {
			logrus.Debugf("[TCP] 规则 #%d Proxy Protocol 头部无效或读取超时: %v", e.ruleID, rawClient.RemoteAddr())
			return
		}
		clientConn = pconn
	}
	if !policyAcquired {
		policyLease, denied := resource.Acquire(e.policy.admission(clientConn.RemoteAddr()))
		if denied >= 0 {
			return
		}
		defer policyLease.Release()
	}

	ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	ctx = resource.WithPending(ctx, pending, e.pendingPeer)

	var targetConn net.Conn
	var actualTarget string
	var err error

	if e.lb != nil && len(e.lb.Targets()) > 0 {
		targetConn, actualTarget, err = e.lb.DialWithFailover(ctx, e.dialerFunc, clientConn.RemoteAddr())
	} else if e.dialerFunc != nil {
		targetConn, err = resource.PendingDial(ctx, e.targetAddr, func() (net.Conn, error) { return e.dialerFunc(ctx, "tcp", e.targetAddr) })
		actualTarget = e.targetAddr
	} else {
		var d net.Dialer
		targetConn, err = resource.PendingDial(ctx, e.targetAddr, func() (net.Conn, error) { return d.DialContext(ctx, "tcp", e.targetAddr) })
		actualTarget = e.targetAddr
	}

	if err != nil {
		e.pendingBudget.ReportRejection(err)
		logrus.Debugf("[TCP] 规则 #%d 连接目标 %s 失败: %v", e.ruleID, actualTarget, err)
		_ = clientConn.Close()
		return
	}
	defer targetConn.Close()
	if !e.track(targetConn) {
		return
	}
	defer e.untrack(targetConn)

	// 发送 Proxy Protocol 头 (若开启)
	if e.proxyProtocol > 0 {
		version := byte(1)
		if e.proxyProtocol == 2 || e.proxyProtocol == 3 {
			version = 2
		}
		srcAddr := toTCPAddr(clientConn.RemoteAddr(), "")
		if srcAddr == nil {
			srcAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}
		}
		dstAddr := toTCPAddr(targetConn.RemoteAddr(), actualTarget)
		if dstAddr == nil {
			dstAddr = toTCPAddr(rawClient.LocalAddr(), "")
		}
		if dstAddr == nil {
			dstAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
		}
		hdr := proxyproto.HeaderProxyFromAddrs(version, srcAddr, dstAddr)
		if hdr != nil {
			if _, wErr := hdr.WriteTo(targetConn); wErr != nil {
				logrus.Warnf("[TCP] 规则 #%d 发送 Proxy Protocol 头部失败: %v", e.ruleID, wErr)
				_ = clientConn.Close()
				_ = targetConn.Close()
				return
			}
		}
	}

	pending.End()
	// Acquire before accounting/policy wrappers so their semantics stay intact.
	// RelayStreams joins both copy workers before these pins are released.
	clientIO, releaseClient, err := relay.BorrowIO(clientConn)
	if err != nil {
		return
	}
	defer releaseClient()
	targetIO, releaseTarget, err := relay.BorrowIO(targetConn)
	if err != nil {
		return
	}
	defer releaseTarget()
	countWritten := func(n uint64) {
		if onTraffic != nil {
			onTraffic(e.ruleID, n)
		}
	}
	// Wrap after PROXY negotiation/header writes; only business payload counts.
	clientEndpoint := newTCPRelayConn(e.ctx, clientIO, e.policy, countWritten)
	targetEndpoint := newTCPRelayConn(e.ctx, targetIO, nil, countWritten)
	RelayStreams(clientEndpoint, targetEndpoint)
}

// StopAdmission cancels new/establishing work without waiting for third-party
// connection Close implementations. Close remains the real reclamation join.
func (e *StreamEngine) StopAdmission() { e.mu.Lock(); e.closed.Store(true); e.cancel(); e.mu.Unlock() }

func (e *StreamEngine) Close() error {
	e.closeOnce.Do(func() {
		e.StopAdmission()
		e.mu.Lock()
		connections := make([]net.Conn, 0, len(e.connections))
		for conn := range e.connections {
			connections = append(connections, conn)
		}
		e.mu.Unlock()
		queue := make(chan net.Conn, len(connections))
		var closing sync.WaitGroup
		for i := 0; i < 8 && i < len(connections); i++ {
			closing.Add(1)
			go func() {
				defer closing.Done()
				for conn := range queue {
					_ = conn.Close()
				}
			}()
		}
		for _, conn := range connections {
			queue <- conn
		}
		close(queue)
		closing.Wait()
		e.wg.Wait()
	})
	return nil
}

func (e *StreamEngine) ActiveConnections() int { return int(e.activeClients.Load()) }
