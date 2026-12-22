package forwarder

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pires/go-proxyproto"
	"hyperrelay/pkg/resource"
)

const (
	tlsInboundHandshakeTimeout     = 5 * time.Second
	tlsInboundMaxHandshakesPerPort = 256
	tlsCertCacheMaxEntries         = 512
)

// TLSInboundRouteSpec describes one SNI/ALPN termination route for an inbound rule.
type TLSInboundRouteSpec struct {
	SNI  string
	ALPN []string
	Cert string
	Key  string
}

type cachedSNICert struct {
	cert      tls.Certificate
	expiresAt time.Time
	lastUsed  time.Time
}

type sniCertCache struct {
	mu      sync.RWMutex
	entries map[string]*cachedSNICert
}

func newSNICertCache() *sniCertCache {
	return &sniCertCache{entries: make(map[string]*cachedSNICert)}
}

func (c *sniCertCache) GetOrCreate(host string) (tls.Certificate, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		host = "localhost"
	}
	now := time.Now()
	c.mu.RLock()
	if item, ok := c.entries[host]; ok && now.Before(item.expiresAt) {
		cert := item.cert
		c.mu.RUnlock()
		return cert, nil
	}
	c.mu.RUnlock()

	cert, validUntil, err := generateSelfSignedSNICert(host, now)
	if err != nil {
		return tls.Certificate{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if item, ok := c.entries[host]; ok && now.Before(item.expiresAt) {
		return item.cert, nil
	}
	if len(c.entries) >= tlsCertCacheMaxEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.entries {
			if oldestKey == "" || v.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.lastUsed
			}
		}
		if oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[host] = &cachedSNICert{
		cert:      cert,
		expiresAt: validUntil.Add(-24 * time.Hour),
		lastUsed:  now,
	}
	return cert, nil
}

func generateSelfSignedSNICert(host string, now time.Time) (tls.Certificate, time.Time, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, time.Time{}, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, time.Time{}, err
	}
	notAfter := now.Add(365 * 24 * time.Hour)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: host,
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		return tls.Certificate{}, time.Time{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, time.Time{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
		Leaf:        leaf,
	}, notAfter, nil
}

type tlsRouteBinding struct {
	leaseID    uint64
	sni        string // "", "example.com", or "*.example.com"
	wildcard   bool
	suffix     string // ".example.com" when wildcard
	alpn       []string
	customCert *tls.Certificate
	engine     *StreamEngine
	onTraffic  func(uint, uint64)
}

type tlsPortMux struct {
	manager             *ListenerManager
	key                 string
	refs                int // manager.mu
	leases              int // manager.mu
	acceptProxyProtocol int // manager.mu (validated consistent across routes on this port)
	trustedProxyCIDRs   []netip.Prefix
	reservedSNIs        map[string]uint64 // manager.mu: sni -> leaseID
	tcp                 net.Listener
	budget              *resource.WorkBudget
	certCache           *sniCertCache
	ctx                 context.Context
	cancel              context.CancelFunc
	handshakeSem        chan struct{}
	wg                  sync.WaitGroup

	mu        sync.RWMutex
	exact     map[string]*tlsRouteBinding
	wildcards []*tlsRouteBinding
	fallback  *tlsRouteBinding
}

// TLSListenerLease is a staged SNI-route registration on a shared TLS inbound port.
type TLSListenerLease struct {
	id       uint64
	mux      *tlsPortMux
	bindings []*tlsRouteBinding
	once     sync.Once
	closed   atomic.Bool
}

var nextTLSLeaseID atomic.Uint64

func normalizeTLSRouteSNI(raw string) string {
	s := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if s == "*" {
		return ""
	}
	return s
}

func isTrustedProxyAddr(addr net.Addr, trusted []netip.Prefix) bool {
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
	if len(trusted) > 0 {
		for _, prefix := range trusted {
			if prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

// PrepareTLS stages one or more SNI routes for a rule on a shared TCP TLS-termination port.
func (m *ListenerManager) PrepareTLS(
	port int,
	loopback bool,
	acceptProxyProtocol int,
	specs []TLSInboundRouteSpec,
	engine *StreamEngine,
	onTraffic func(uint, uint64),
) (*TLSListenerLease, error) {
	if len(specs) == 0 {
		return nil, errors.New("empty TLS inbound route specifications")
	}
	if engine == nil {
		return nil, errors.New("missing stream engine for TLS inbound")
	}

	leaseID := nextTLSLeaseID.Add(1)
	bindings := make([]*tlsRouteBinding, 0, len(specs))
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		sni := normalizeTLSRouteSNI(spec.SNI)
		if seen[sni] {
			return nil, fmt.Errorf("duplicate TLS SNI in rule: %q", sni)
		}
		seen[sni] = true
		var customCert *tls.Certificate
		if spec.Cert != "" || spec.Key != "" {
			pair, err := tls.X509KeyPair([]byte(spec.Cert), []byte(spec.Key))
			if err != nil {
				return nil, fmt.Errorf("invalid custom TLS keypair: %w", err)
			}
			customCert = &pair
		}
		b := &tlsRouteBinding{
			leaseID:    leaseID,
			sni:        sni,
			alpn:       append([]string(nil), spec.ALPN...),
			customCert: customCert,
			engine:     engine,
			onTraffic:  onTraffic,
		}
		if strings.HasPrefix(sni, "*.") {
			b.wildcard = true
			b.suffix = strings.TrimPrefix(sni, "*") // ".example.com"
		}
		bindings = append(bindings, b)
	}

	host := ""
	if loopback {
		host = "127.0.0.1"
	}
	key := "tcp" + net.JoinHostPort(host, strconv.Itoa(port))

	m.mu.Lock()
	if m.ports[key] != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("listener already owned by plain TCP: %s", key)
	}
	mux := m.tlsMuxes[key]
	if mux != nil {
		if mux.leases > 0 && mux.acceptProxyProtocol != acceptProxyProtocol {
			m.mu.Unlock()
			return nil, fmt.Errorf("shared TLS port %d accept_proxy_protocol mismatch", port)
		}
		for _, b := range bindings {
			if owner, exists := mux.reservedSNIs[b.sni]; exists && owner != leaseID {
				m.mu.Unlock()
				return nil, fmt.Errorf("TLS SNI %q already owned on port %d", b.sni, port)
			}
		}
	} else {
		if !m.budget.TryAcquire() {
			m.mu.Unlock()
			m.budget.ReportRejection()
			return nil, resource.ErrListenerCapacity
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			m.budget.Release()
			m.mu.Unlock()
			return nil, err
		}
		ctx, cancel := context.WithCancel(context.Background())
		var trusted []netip.Prefix
		if env := strings.TrimSpace(os.Getenv("HYPERRELAY_TRUSTED_PROXY_CIDRS")); env != "" {
			trusted = parseTrustedProxyCIDRs(env)
		}
		mux = &tlsPortMux{
			manager:             m,
			key:                 key,
			acceptProxyProtocol: acceptProxyProtocol,
			trustedProxyCIDRs:   trusted,
			reservedSNIs:        make(map[string]uint64),
			tcp:                 ln,
			budget:              m.budget,
			certCache:           newSNICertCache(),
			ctx:                 ctx,
			cancel:              cancel,
			handshakeSem:        make(chan struct{}, tlsInboundMaxHandshakesPerPort),
			exact:               make(map[string]*tlsRouteBinding),
		}
		m.tlsMuxes[key] = mux
		mux.start()
	}

	if mux.leases == 0 {
		mux.acceptProxyProtocol = acceptProxyProtocol
	}
	for _, b := range bindings {
		mux.reservedSNIs[b.sni] = leaseID
	}
	mux.refs++
	mux.leases++
	m.mu.Unlock()

	return &TLSListenerLease{id: leaseID, mux: mux, bindings: bindings}, nil
}

func (mux *tlsPortMux) start() {
	mux.wg.Add(1)
	go func() {
		defer mux.wg.Done()
		for {
			rawConn, err := mux.tcp.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(5 * time.Millisecond)
				continue
			}
			select {
			case mux.handshakeSem <- struct{}{}:
				mux.wg.Add(1)
				go func(c net.Conn) {
					defer mux.wg.Done()
					defer func() { <-mux.handshakeSem }()
					mux.handleAccepted(c)
				}(rawConn)
			default:
				_ = rawConn.Close()
			}
		}
	}()
}

func (mux *tlsPortMux) matchSNI(serverName string) *tlsRouteBinding {
	sni := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(serverName), "."))
	mux.mu.RLock()
	defer mux.mu.RUnlock()
	if sni != "" {
		if b, ok := mux.exact[sni]; ok {
			return b
		}
		for _, w := range mux.wildcards {
			if len(sni) > len(w.suffix) && strings.HasSuffix(sni, w.suffix) {
				return w
			}
		}
	}
	return mux.fallback
}

func (mux *tlsPortMux) handleAccepted(rawConn net.Conn) {
	conn := rawConn
	if mux.acceptProxyProtocol == 1 {
		if !isTrustedProxyAddr(rawConn.RemoteAddr(), mux.trustedProxyCIDRs) {
			_ = rawConn.Close()
			return
		}
		pconn := proxyproto.NewConn(rawConn, proxyproto.SetReadHeaderTimeout(defaultProxyHeaderTimeout))
		// Trigger header parse now before TLS handshake so malformed headers fail early.
		_ = rawConn.SetReadDeadline(time.Now().Add(defaultProxyHeaderTimeout))
		if pconn.ProxyHeader() == nil {
			_ = pconn.Close()
			return
		}
		conn = pconn
	}

	var matched *tlsRouteBinding
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			route := mux.matchSNI(hello.ServerName)
			if route == nil {
				return nil, errors.New("no matching TLS inbound rule for SNI")
			}
			matched = route
			var cert tls.Certificate
			if route.customCert != nil {
				cert = *route.customCert
			} else {
				certHost := strings.TrimSpace(hello.ServerName)
				if certHost == "" && route.sni != "" && !route.wildcard {
					certHost = route.sni
				}
				var err error
				cert, err = mux.certCache.GetOrCreate(certHost)
				if err != nil {
					return nil, err
				}
			}
			return &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
				NextProtos:   route.alpn,
			}, nil
		},
	}

	tlsConn := tls.Server(conn, tlsCfg)
	hsCtx, cancel := context.WithTimeout(mux.ctx, tlsInboundHandshakeTimeout)
	defer cancel()
	_ = conn.SetDeadline(time.Now().Add(tlsInboundHandshakeTimeout))
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		_ = tlsConn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if matched == nil || matched.engine == nil {
		_ = tlsConn.Close()
		return
	}
	matched.engine.Admit(tlsConn, matched.onTraffic)
}

func (mux *tlsPortMux) release(lease bool, releaseSNIs []string, leaseID uint64) {
	m := mux.manager
	m.mu.Lock()
	mux.refs--
	if lease {
		mux.leases--
		for _, sni := range releaseSNIs {
			if mux.reservedSNIs[sni] == leaseID {
				delete(mux.reservedSNIs, sni)
			}
		}
	}
	last := mux.refs == 0
	if last {
		delete(m.tlsMuxes, mux.key)
		mux.cancel()
		_ = mux.tcp.Close()
	}
	m.mu.Unlock()
	if last {
		mux.wg.Wait()
		mux.budget.Release()
	}
}

// Activate publishes this lease's SNI routes into the live TLS mux lookup tables.
func (l *TLSListenerLease) Activate() {
	if l == nil || l.mux == nil || l.closed.Load() {
		return
	}
	mux := l.mux
	mux.mu.Lock()
	defer mux.mu.Unlock()
	if l.closed.Load() {
		return
	}
	for _, b := range l.bindings {
		if b.sni == "" {
			mux.fallback = b
		} else if b.wildcard {
			replaced := false
			for i, existing := range mux.wildcards {
				if existing.sni == b.sni {
					mux.wildcards[i] = b
					replaced = true
					break
				}
			}
			if !replaced {
				mux.wildcards = append(mux.wildcards, b)
			}
		} else {
			mux.exact[b.sni] = b
		}
	}
}

// Deactivate removes this lease's SNI routes from live TLS dispatch without closing existing connections.
func (l *TLSListenerLease) Deactivate() {
	if l == nil || l.mux == nil {
		return
	}
	mux := l.mux
	mux.mu.Lock()
	defer mux.mu.Unlock()
	for _, b := range l.bindings {
		if b.sni == "" {
			if mux.fallback == b {
				mux.fallback = nil
			}
		} else if b.wildcard {
			kept := mux.wildcards[:0]
			for _, existing := range mux.wildcards {
				if existing != b {
					kept = append(kept, existing)
				}
			}
			mux.wildcards = kept
		} else {
			if mux.exact[b.sni] == b {
				delete(mux.exact, b.sni)
			}
		}
	}
}

// Close deactivates and releases this lease's reference on the shared TLS port mux.
func (l *TLSListenerLease) Close() error {
	if l == nil || l.mux == nil {
		return nil
	}
	l.once.Do(func() {
		l.closed.Store(true)
		l.Deactivate()
		snis := make([]string, 0, len(l.bindings))
		for _, b := range l.bindings {
			snis = append(snis, b.sni)
		}
		l.mux.release(true, snis, l.id)
	})
	return nil
}
