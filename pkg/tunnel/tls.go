package tunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/quic-go/quic-go/nativebudget"
	"io"
	"net"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/xtaci/smux"

	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

const (
	tlsTunnelALPN         = "hyperrelay-tls"
	tlsSmuxV2ALPN         = "hyperrelay-tls-smux-v2"
	tlsFastAuthALPN       = "hyperrelay-tls-fastauth"
	tlsSmuxV2FastAuthALPN = "hyperrelay-tls-smux-v2-fastauth"
	tlsSmuxLongRTT        = 40 * time.Millisecond
)

func tlsTunnelALPNs(enableV2 bool) []string {
	if enableV2 {
		return []string{tlsSmuxV2FastAuthALPN, tlsSmuxV2ALPN, tlsFastAuthALPN, tlsTunnelALPN}
	}
	return []string{tlsFastAuthALPN, tlsTunnelALPN}
}

func tlsClientALPNs(enableV2, allowFastAuth bool) []string {
	if allowFastAuth {
		return tlsTunnelALPNs(enableV2)
	}
	if enableV2 {
		return []string{tlsSmuxV2ALPN, tlsTunnelALPN}
	}
	return []string{tlsTunnelALPN}
}

func tlsSmuxVersion(state tls.ConnectionState) int {
	if state.NegotiatedProtocol == tlsSmuxV2ALPN || state.NegotiatedProtocol == tlsSmuxV2FastAuthALPN {
		return 2
	}
	return 1
}

func tlsFastAuthNegotiated(state tls.ConnectionState) bool {
	return state.NegotiatedProtocol == tlsFastAuthALPN || state.NegotiatedProtocol == tlsSmuxV2FastAuthALPN
}

func configureTLSSmux(cfg *smux.Config, conn *tls.Conn) {
	cfg.Version = tlsSmuxVersion(conn.ConnectionState())
	if cfg.Version != 2 {
		return
	}
	raw := conn.NetConn()
	if peek, ok := raw.(*PeekConn); ok {
		raw = peek.Conn
	}
	if tunnelTCPRTT(raw) >= tlsSmuxLongRTT {
		// Leave 1 MiB of the session credit outside any one stream's window.
		cfg.MaxStreamBuffer = 3 * 1024 * 1024
	}
}

// PeekConn 包装带有探测前缀字节的 net.Conn
type PeekConn struct {
	net.Conn
	r io.Reader
}

func (c *PeekConn) Read(b []byte) (int, error) {
	return c.r.Read(b)
}

// NewTLSTunnelClient 兼容旧版调用的 TLS/tls_simple 客户端构造函数
func NewTLSTunnelClient(serverAddr string) (Client, error) {
	return NewClient("tls_simple", serverAddr, DefaultPoolSize)
}

// TLSTunnelServer 出口服务端 TLS 1.3 + smux 多路复用监听器
type TLSTunnelServer struct {
	nativeBudget *nativebudget.Budget
	security     *ServerSecurity
	ownsSecurity bool
	connections  map[net.Conn]struct{}
	listenPort   int
	tlsConfig    *tls.Config
	listener     net.Listener
	wsListener   *wsTunnelListener
	mu           sync.Mutex
	closed       bool
	dialerFunc    func(network, addr string) (net.Conn, error)
	inbound       *resource.InboundBudget
	unauth        unauthTransportGate
	unauthTimeout time.Duration
}

func NewTLSTunnelServer(listenPort int, dialerFunc ...func(network, addr string) (net.Conn, error)) *TLSTunnelServer {
	var dialer func(network, addr string) (net.Conn, error)
	if len(dialerFunc) > 0 && dialerFunc[0] != nil {
		dialer = dialerFunc[0]
	} else {
		dialer = func(network, addr string) (net.Conn, error) {
			return net.DialTimeout(network, addr, 5*time.Second)
		}
	}

	security := NewServerSecurity(NewIdentity())
	tlsConf, err := security.Identity.TLSConfig()
	if err != nil {
		logrus.Errorf("GenerateTLSConfig for TLSTunnelServer failed: %v", err)
	}
	if tlsConf != nil {
		tlsConf.NextProtos = tlsTunnelALPNs(false)
	}
	return &TLSTunnelServer{
		nativeBudget: nativebudget.New(nativebudget.Process, nativebudget.PoolLimit),
		listenPort:   listenPort, security: security, ownsSecurity: true, connections: make(map[net.Conn]struct{}),
		inbound:    resource.ProcessInbound(),
		tlsConfig:  tlsConf,
		dialerFunc: dialer,
	}
}

func (ts *TLSTunnelServer) Start() error {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if ts.closed {
		return net.ErrClosed
	}
	lc := net.ListenConfig{Control: tunnelTCPListenControl}
	l, err := lc.Listen(context.Background(), "tcp", fmt.Sprintf(":%d", ts.listenPort))
	if err != nil {
		return err
	}
	ts.listener = l
	var alpn []string
	if ts.tlsConfig != nil {
		alpn = ts.tlsConfig.NextProtos
	}
	logrus.Infof("[TLS Tunnel Server] 出口 TLS/tls_simple (TCP) 多路复用隧道已监听: 0.0.0.0:%d (ALPN: %v)", ts.listenPort, alpn)

	go func() {
		for {
			rawConn, err := l.Accept()
			if err != nil {
				break
			}
			if tcpConn, ok := rawConn.(*net.TCPConn); ok {
				_ = tcpConn.SetNoDelay(true)
				tuneTunnelTCPWriteQueue(tcpConn)
			}
			if admission := ts.admitIncoming(rawConn); admission != nil {
				go ts.serveIncoming(rawConn, admission)
			}
		}
	}()

	return nil
}

func (ts *TLSTunnelServer) handleIncomingConn(conn net.Conn) {
	if admission := ts.admitIncoming(conn); admission != nil {
		ts.serveIncoming(conn, admission)
	}
}

func (ts *TLSTunnelServer) admitIncoming(conn net.Conn) *resource.InboundTransport {
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		conn.Close()
		return nil
	}
	admission, err := ts.inbound.BeginTransport()
	if err != nil {
		ts.mu.Unlock()
		ts.inbound.ReportRejection(err)
		conn.Close()
		return nil
	}
	ts.connections[conn] = struct{}{}
	ts.mu.Unlock()
	return admission
}

func (ts *TLSTunnelServer) releaseIncoming(conn net.Conn, admission *resource.InboundTransport) error {
	err := conn.Close()
	ts.mu.Lock()
	delete(ts.connections, conn)
	ts.mu.Unlock()
	admission.Release()
	return err
}

func (ts *TLSTunnelServer) serveIncoming(conn net.Conn, admission *resource.InboundTransport) {
	var handedOff bool
	defer func() {
		if !handedOff {
			_ = ts.releaseIncoming(conn, admission)
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(EstablishmentTimeout))
	// 探测首字节判断协议类型:
	// 0x16: TLS 握手 (tls / tls_simple)
	// 'G' (0x47) / 'P' (0x50): WebSocket HTTP 握手请求 (ws)
	// 其他 (如 0x01 / 0x02): 内网明文 smux (http)
	firstByte := make([]byte, 1)
	if _, err := io.ReadFull(conn, firstByte); err != nil {
		return
	}
	peekConn := &PeekConn{Conn: conn, r: io.MultiReader(bytes.NewReader(firstByte), conn)}

	if firstByte[0] == 0x16 {
		// TLS 握手 (tls / tls_simple)
		tlsConn := tls.Server(peekConn, ts.tlsConfig)
		if err := tlsConn.Handshake(); err != nil {
			logrus.Debugf("[TLS Tunnel Server] Handshake failed: %v", err)
			return
		}
		ts.serveSmux(tlsConn, admission)
		return
	}

	if !ts.security.AllowPlaintext || !PrivateAddress(conn.RemoteAddr().String()) {
		return
	}
	if firstByte[0] == 'G' || firstByte[0] == 'P' {
		// WebSocket HTTP 升级请求 (ws)
		handedOff = ts.dispatchWebSocket(peekConn, admission)
		return
	}

	// 内网明文 smux (http)
	ts.serveSmux(withTCPVectorWrites(peekConn, conn), admission)
}

func (ts *TLSTunnelServer) unauthGrace() time.Duration {
	if ts.unauthTimeout > 0 {
		return ts.unauthTimeout
	}
	return EstablishmentTimeout
}

func (ts *TLSTunnelServer) serveSmux(conn net.Conn, admission *resource.InboundTransport) {
	_ = conn.SetDeadline(time.Time{})
	tlsConn, isTLS := conn.(*tls.Conn)
	peerAuthed := !isTLS // Plaintext paths already passed AllowPlaintext && PrivateAddress.
	fastPeer := ""
	if isTLS {
		state := tlsConn.ConnectionState()
		if peer, valid := verifyPeerLeafCert(state); valid {
			if tlsFastAuthNegotiated(state) {
				fastPeer = peer
			}
			if ts.security.AllowsPeer(peer) {
				peerAuthed = true
			}
		}
	}
	markAuthed := func() {}
	if !peerAuthed {
		var releaseUnauth func()
		var ok bool
		markAuthed, releaseUnauth, ok = ts.unauth.begin(ts.unauthGrace(), func() {
			_ = conn.Close()
		})
		if !ok {
			_ = conn.Close()
			return
		}
		defer releaseUnauth()
	}
	smuxCfg := smux.DefaultConfig()
	smuxCfg.NativeMemoryBudget = ts.nativeBudget
	smuxCfg.MaxReceiveBuffer = 4 * 1024 * 1024
	smuxCfg.MaxStreamBuffer = 2 * 1024 * 1024
	if isTLS {
		configureTLSSmux(smuxCfg, tlsConn)
	}
	sess, err := smux.Server(conn, smuxCfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer sess.Close()

	for {
		stream, err := sess.AcceptStream()
		if err != nil {
			break
		}
		authorizing, err := admission.BeginAuthorize()
		if err != nil {
			ts.inbound.ReportRejection(err)
			stream.Close()
			continue
		}
		go ts.handleStream(stream, authorizing, markAuthed, fastPeer)
	}
}

// NewHTTPTunnelClient 兼容旧版调用的 HTTP 客户端构造函数
func NewHTTPTunnelClient(serverAddr string) (Client, error) {
	return NewClient("http", serverAddr, DefaultPoolSize)
}

func (ts *TLSTunnelServer) handleStream(stream *smux.Stream, authorizing *resource.InboundAuthorization, markAuthed func(), fastPeer string) {
	defer authorizing.Release()
	_ = stream.SetDeadline(time.Now().Add(EstablishmentTimeout))
	defer stream.Close()

	request, err := serverAuthorizeWithPeer(stream, ts.security, fastPeer)
	if err != nil || request.mode == 2 {
		_, _ = stream.Write([]byte{2})
		return
	}
	if markAuthed != nil && ts.security.AllowsPeer(request.peer) {
		markAuthed()
	}
	isUDP := request.mode == 1

	if isUDP {
		udpConn, err := ts.security.Dial(request, ts.dialerFunc)
		if err != nil {
			_, _ = stream.Write([]byte{dialReply(err)})
			return
		}
		defer udpConn.Close()

		if _, err := stream.Write([]byte{0x00}); err != nil {
			return
		}
		authorizing.Accept()

		_ = stream.SetDeadline(time.Time{})
		framed := NewFramedPacketConn(stream)
		errChan := make(chan error, 2)
		forwardWork, returnWork := authorizing.RetainTransport(), authorizing.RetainTransport()
		// Stream -> UDP
		go func() {
			defer forwardWork.Release()
			udpIO, releaseIO, err := relay.BorrowIO(udpConn)
			if err != nil {
				errChan <- err
				return
			}
			defer releaseIO()
			errChan <- copyFramesToPackets(framed.Conn, udpIO)
		}()
		// UDP -> Stream
		go func() {
			defer returnWork.Release()
			udpIO, releaseIO, err := relay.BorrowIO(udpConn)
			if err != nil {
				errChan <- err
				return
			}
			defer releaseIO()
			errChan <- copyPacketsToFrames(udpIO, framed)
		}()
		<-errChan
		return
	}

	targetConn, err := ts.security.Dial(request, ts.dialerFunc)
	if err != nil {
		_, _ = stream.Write([]byte{dialReply(err)})
		return
	}
	defer targetConn.Close()

	if _, err := stream.Write([]byte{0x00}); err != nil {
		return
	}
	authorizing.Accept()

	_ = stream.SetDeadline(time.Time{})
	relay.Streams(stream, targetConn)

}

func (ts *TLSTunnelServer) Close() error {
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		return nil
	}
	ts.closed = true
	listener := ts.listener
	wsListener := ts.wsListener
	connections := make([]net.Conn, 0, len(ts.connections))
	for conn := range ts.connections {
		connections = append(connections, conn)
	}
	ts.mu.Unlock()
	if wsListener != nil {
		_ = wsListener.Close()
	}
	if ts.ownsSecurity {
		ts.security.Close()
	}
	var e error
	if listener != nil {
		e = listener.Close()
	}
	for _, conn := range connections {
		conn.Close()
	}
	return e
}

func (ts *TLSTunnelServer) SetSecurity(security *ServerSecurity) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.listener != nil || security == nil || security.Identity == nil {
		return errors.New("security must be configured before start")
	}
	config, e := security.Identity.TLSConfig()
	if e != nil {
		return e
	}
	config.NextProtos = tlsTunnelALPNs(false)
	if ts.tlsConfig != nil {
		config.NextProtos = ts.tlsConfig.NextProtos
	}
	if ts.ownsSecurity {
		ts.security.Close()
	}
	ts.security = security
	ts.ownsSecurity = false
	ts.tlsConfig = config
	return nil
}

// EnableTLSSmuxV2 advertises TLS SMUX v2 while retaining ALPN for v1 peers.
func (ts *TLSTunnelServer) EnableTLSSmuxV2() error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.listener != nil || ts.closed || ts.tlsConfig == nil {
		return errors.New("TLS SMUX version must be configured before start")
	}
	ts.tlsConfig.NextProtos = tlsTunnelALPNs(true)
	return nil
}
