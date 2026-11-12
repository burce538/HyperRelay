package forwarder

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pires/go-proxyproto"
	"github.com/sirupsen/logrus"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

// StreamEngineConfig is immutable once its engine accepts work. The engine owns
// accepted business connections, while its caller owns listening/dispatch.
type StreamEngineConfig struct {
	RuleID        uint
	TargetAddr    string
	Dialer        DialFunc
	Policy        *RulePolicy
	LoadBalancer  *LoadBalancer
	ProxyProtocol int
	PendingPeer   string
}

// StreamEngine owns TCP admission, establishment, counted relay and real
// reclamation. It neither binds a listener nor owns a physical tunnel pool.
type StreamEngine struct {
	ruleID        uint
	targetAddr    string
	dialerFunc    DialFunc
	ctx           context.Context
	cancel        context.CancelFunc
	closed        atomic.Bool
	started       atomic.Bool
	mu            sync.Mutex
	connections   map[net.Conn]struct{}
	wg            sync.WaitGroup
	closeOnce     sync.Once
	activeClients atomic.Int64
	processTCP    *resource.TCPWorkBudget
	pendingBudget *resource.PendingBudget
	pendingPeer   string
	policy        *RulePolicy
	lb            *LoadBalancer
	proxyProtocol int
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
	ctx, cancel := context.WithCancel(context.Background())
	return &StreamEngine{ruleID: cfg.RuleID, targetAddr: cfg.TargetAddr, dialerFunc: cfg.Dialer, ctx: ctx, cancel: cancel, connections: make(map[net.Conn]struct{}), processTCP: resource.ProcessTCP(), pendingBudget: resource.ProcessPending(), pendingPeer: cfg.PendingPeer, policy: policy, lb: lb, proxyProtocol: cfg.ProxyProtocol}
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
	admission, denied := resource.Acquire(resource.Reservation{Acquire: e.processTCP.TryAcquire, Release: e.processTCP.Release}, e.policy.admission(conn.RemoteAddr()))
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
	go func() { defer e.wg.Done(); e.handleConn(conn, onTraffic, admission, pending) }()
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

func toTCPAddr(addr net.Addr, fallback string) net.Addr {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp
	}
	if addr != nil {
		if parsed, err := net.ResolveTCPAddr("tcp", addr.String()); err == nil {
			return parsed
		}
	}
	if fallback != "" {
		if parsed, err := net.ResolveTCPAddr("tcp", fallback); err == nil {
			return parsed
		}
	}
	return addr
}

func (e *StreamEngine) handleConn(clientConn net.Conn, onTraffic func(ruleID uint, delta uint64), admission *resource.Lease, pending *resource.Pending) {
	defer e.activeClients.Add(-1)
	defer admission.Release()
	defer pending.End()
	defer e.untrack(clientConn)
	defer clientConn.Close()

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
		srcAddr := toTCPAddr(clientConn.RemoteAddr(), "127.0.0.1:0")
		dstAddr := toTCPAddr(targetConn.RemoteAddr(), actualTarget)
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
