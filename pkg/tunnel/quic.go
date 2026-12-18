package tunnel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"github.com/quic-go/quic-go/nativebudget"
	"io"
	"math/big"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/sirupsen/logrus"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

const (
	QuicALPN         = "hyperrelay-quic"
	QuicFastAuthALPN = "hyperrelay-quic-fastauth"
)

// GenerateTLSConfig 动态在内存中生成自签 ECDSA TLS 1.3 证书 (零证书文件依赖)
func GenerateTLSConfig() (*tls.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate ecdsa key: %w", err)
	}

	template := x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: "hyperrelay-tunnel"},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("failed to create self-signed cert: %w", err)
	}

	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal private key: %w", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to parse x509 key pair: %w", err)
	}

	return &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		NextProtos:   []string{QuicALPN},
	}, nil
}

// QuicStreamConn 将 *quic.Stream 封装为满足标准 net.Conn 接口的流对象
type QuicStreamConn struct {
	*quic.Stream
	localAddr  net.Addr
	remoteAddr net.Addr
	sendState  atomic.Uint32 // 0=open, 1=graceful FIN, 2=aborted
}

func NewQuicStreamConn(stream *quic.Stream, local net.Addr, remote net.Addr) *QuicStreamConn {
	return &QuicStreamConn{
		Stream:     stream,
		localAddr:  local,
		remoteAddr: remote,
	}
}

func (c *QuicStreamConn) LocalAddr() net.Addr {
	return c.localAddr
}

func (c *QuicStreamConn) RemoteAddr() net.Addr {
	return c.remoteAddr
}

func (c *QuicStreamConn) CloseWrite() error {
	if c.sendState.CompareAndSwap(0, 1) {
		return c.Stream.Close()
	}
	if c.sendState.Load() == 2 {
		return io.ErrClosedPipe
	}
	return nil
}

func (c *QuicStreamConn) Close() error {
	c.Stream.CancelRead(0)
	// Preserve data already queued with a graceful FIN. An abort must instead
	// interrupt a concurrent Write; Stream.Close alone does not do that.
	if c.sendState.CompareAndSwap(0, 2) {
		c.Stream.CancelWrite(0)
	}
	return nil
}

// NewQUICTunnelClient 兼容旧版调用的 QUIC 客户端构造函数
func NewQUICTunnelClient(serverAddr string) (Client, error) {
	return NewClient("quic", serverAddr, DefaultPoolSize)
}

// QUICTunnelServer 基于 quic-go 的出口多路复用隧道监听器
type QUICTunnelServer struct {
	nativeBudget    *nativebudget.Budget
	security        *ServerSecurity
	ownsSecurity    bool
	connections     map[*quic.Conn]struct{}
	listenPort      int
	listener        *quic.Listener
	closed          bool
	mu              sync.Mutex
	dialerFunc      func(network, addr string) (net.Conn, error)
	inbound         *resource.InboundBudget
	unauth          unauthTransportGate
	unauthTimeout   time.Duration
	transport       *quic.Transport
	udpSocket       net.PacketConn
	rust            *RustQUIC
	rustListener    *net.UnixConn
	rustAddr        net.Addr
	rustConnections map[*rustQUICConn]struct{}
}

func NewQUICTunnelServer(listenPort int, dialerFunc func(network, addr string) (net.Conn, error)) *QUICTunnelServer {
	if dialerFunc == nil {
		dialerFunc = func(network, addr string) (net.Conn, error) {
			return net.DialTimeout(network, addr, 5*time.Second)
		}
	}
	return &QUICTunnelServer{
		nativeBudget: nativebudget.New(nativebudget.Process, nativebudget.PoolLimit),
		listenPort:   listenPort, security: NewServerSecurity(NewIdentity()), ownsSecurity: true, connections: make(map[*quic.Conn]struct{}),
		inbound:    resource.ProcessInbound(),
		dialerFunc: dialerFunc,
	}
}

func (qs *QUICTunnelServer) Start() error {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	if qs.closed {
		return net.ErrClosed
	}
	if qs.rust != nil {
		ctx, cancel := context.WithTimeout(context.Background(), EstablishmentTimeout)
		defer cancel()
		addr := fmt.Sprintf("0.0.0.0:%d", qs.listenPort)
		listener, actual, err := qs.rust.listen(ctx, addr, qs.security.Identity, int(min(qs.inbound.TransportLimit(), 4096)))
		if err != nil {
			return err
		}
		qs.rustListener = listener
		qs.rustAddr = actual
		qs.rustConnections = make(map[*rustQUICConn]struct{})
		go qs.acceptRust(listener)
		return nil
	}
	tlsConf, err := qs.security.Identity.TLSConfig()
	if err != nil {
		return err
	}

	tlsConf.NextProtos = []string{QuicFastAuthALPN, QuicALPN}
	quicConf := &quic.Config{
		EnableDatagrams:                true,
		MaxIdleTimeout:                 30 * time.Second,
		KeepAlivePeriod:                10 * time.Second,
		InitialStreamReceiveWindow:     16 * 1024 * 1024,
		MaxStreamReceiveWindow:         64 * 1024 * 1024,
		InitialConnectionReceiveWindow: 32 * 1024 * 1024,
		MaxConnectionReceiveWindow:     128 * 1024 * 1024,
	}

	udp, err := net.ListenUDP("udp", &net.UDPAddr{Port: qs.listenPort})
	if err != nil {
		// Fall back to IPv4-only on hosts with IPv6 disabled at the kernel level.
		udp, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: qs.listenPort})
	}
	if err != nil {
		return fmt.Errorf("quic listen on :%d failed: %w", qs.listenPort, err)
	}
	socket := wrapQUICListenerSocket(udp)
	transport := &quic.Transport{Conn: socket, ConnContext: qs.inboundContext, NativeMemoryBudget: qs.nativeBudget}
	listener, err := transport.Listen(tlsConf, quicConf)
	if err != nil {
		transport.Close()
		socket.Close()
		return fmt.Errorf("quic listen on :%d failed: %w", qs.listenPort, err)
	}
	qs.listener = listener
	qs.transport, qs.udpSocket = transport, socket
	logrus.Infof("[QUIC Server] 出口 QUIC (UDP) 多路复用隧道已监听: %s (ALPN: %v)", listener.Addr(), tlsConf.NextProtos)

	go qs.acceptLoop()
	return nil
}

func (qs *QUICTunnelServer) Addr() net.Addr {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	if qs.rustAddr != nil {
		return qs.rustAddr
	}
	if qs.listener != nil {
		return qs.listener.Addr()
	}
	return nil
}

type inboundContextKey struct{}

func (qs *QUICTunnelServer) inboundContext(ctx context.Context, _ *quic.ClientInfo) (context.Context, error) {
	admission, err := qs.inbound.BeginTransport()
	if err != nil {
		qs.inbound.ReportRejection(err)
		return nil, err
	}
	budget, metadata, err := nativeQUICAdmission(qs.nativeBudget)
	if err != nil {
		admission.Release()
		return nil, err
	}
	context.AfterFunc(ctx, func() { metadata.Release(); admission.Release() })
	ctx = nativebudget.WithContext(ctx, budget)
	return context.WithValue(ctx, inboundContextKey{}, admission), nil
}

func (qs *QUICTunnelServer) acceptLoop() {
	ctx := context.Background()
	for {
		conn, err := qs.listener.Accept(ctx)
		if err != nil {
			qs.mu.Lock()
			isClosed := qs.closed
			qs.mu.Unlock()
			if isClosed {
				break
			}
			logrus.Warnf("[QUIC Server] Accept 异常: %v", err)
			continue
		}

		go qs.handleConnection(conn)
	}
}

type quicServerConnSession struct {
	conn     quicWire
	fastPeer string
	channels sync.Map // map[uint32]*quicServerChannel
}

type quicServerChannel struct {
	ready      atomic.Bool
	channelID  uint32
	targetConn net.Conn
	stream     quicWireStream
	closed     atomic.Bool
}

func (s *quicServerConnSession) datagramReceiveLoop() {
	ctx := s.conn.Context()
	for {
		data, err := s.conn.ReceiveDatagram(ctx)
		if err != nil {
			break
		}
		if len(data) < 4 {
			continue
		}
		channelID := binary.BigEndian.Uint32(data[0:4])
		if diagnostics.Enabled.Load() {
			quicCounters.datagramReceived.Add(1)
		}
		payload := data[4:]
		if val, ok := s.channels.Load(channelID); ok {
			ch := val.(*quicServerChannel)
			if ch.ready.Load() && !ch.closed.Load() && ch.targetConn != nil {
				n, err := ch.targetConn.Write(payload)
				if diagnostics.Enabled.Load() && (err != nil || n != len(payload)) {
					quicCounters.targetWriteErrors.Add(1)
				}
			}
		} else if diagnostics.Enabled.Load() {
			quicCounters.unknownChannels.Add(1)
		}
	}
}

func (qs *QUICTunnelServer) unauthGrace() time.Duration {
	if qs.unauthTimeout > 0 {
		return qs.unauthTimeout
	}
	return EstablishmentTimeout
}

func (qs *QUICTunnelServer) handleConnection(conn *quic.Conn) {
	admission, ok := conn.Context().Value(inboundContextKey{}).(*resource.InboundTransport)
	if !ok {
		conn.CloseWithError(0, "missing transport admission")
		return
	}
	qs.mu.Lock()
	if qs.closed {
		qs.mu.Unlock()
		conn.CloseWithError(0, "server closed")
		return
	}
	qs.connections[conn] = struct{}{}
	qs.mu.Unlock()
	defer func() {
		conn.CloseWithError(0, "session ended")
		qs.mu.Lock()
		delete(qs.connections, conn)
		qs.mu.Unlock()
	}()
	tlsState := conn.ConnectionState().TLS
	peerAuthed := false
	fastPeer := ""
	if peer, valid := verifyPeerLeafCert(tlsState); valid {
		if tlsState.NegotiatedProtocol == QuicFastAuthALPN {
			fastPeer = peer
		}
		if qs.security.AllowsPeer(peer) {
			peerAuthed = true
		}
	}
	qs.handleTransport(nativeQUICWire{conn}, admission, peerAuthed, fastPeer)
}

func (qs *QUICTunnelServer) acceptRust(listener *net.UnixConn) {
	for {
		info, err := readRustReply(listener)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), EstablishmentTimeout)
		watch, _, err := qs.rust.call(ctx, rustRequest{Op: "watch", ID: info.ID})
		cancel()
		if err != nil {
			continue
		}
		conn := qs.rust.connection(watch, info)
		admission, err := qs.inbound.BeginTransport()
		if err != nil {
			qs.inbound.ReportRejection(err)
			_ = conn.CloseWithError(0, "transport budget")
			continue
		}
		qs.mu.Lock()
		if qs.closed {
			qs.mu.Unlock()
			_ = conn.CloseWithError(0, "server closed")
			admission.Release()
			return
		}
		qs.rustConnections[conn] = struct{}{}
		qs.mu.Unlock()
		go func() {
			defer admission.Release()
			defer func() {
				_ = conn.CloseWithError(0, "session ended")
				qs.mu.Lock()
				delete(qs.rustConnections, conn)
				qs.mu.Unlock()
			}()
			qs.handleTransport(conn, admission, false, "")
		}()
	}
}

func (qs *QUICTunnelServer) handleTransport(conn quicWire, admission *resource.InboundTransport, peerAuthed bool, fastPeer string) {
	logrus.Infof("[QUIC Server] 收到来自入口节点 %s 的 QUIC 隧道长连接", conn.RemoteAddr())
	ctx := conn.Context()

	markAuthed := func() {}
	if !peerAuthed {
		var releaseUnauth func()
		var ok bool
		markAuthed, releaseUnauth, ok = qs.unauth.begin(qs.unauthGrace(), func() {
			_ = conn.CloseWithError(0, "unauthenticated idle timeout")
		})
		if !ok {
			_ = conn.CloseWithError(0, "unauthenticated transport limit")
			return
		}
		defer releaseUnauth()
	}

	sess := &quicServerConnSession{
		conn:     conn,
		fastPeer: fastPeer,
	}
	// 启动该物理长连接的 RFC 9221 原生 Datagram 统一解包接收循环
	receiver := admission.Retain()
	if receiver == nil {
		return
	}
	go func() { defer receiver.Release(); sess.datagramReceiveLoop() }()

	for {
		stream, err := conn.Accept(ctx)
		if err != nil {
			break
		}

		authorizing, err := admission.BeginAuthorize()
		if err != nil {
			qs.inbound.ReportRejection(err)
			_ = stream.Close()
			continue
		}
		go qs.handleStream(sess, stream, authorizing, markAuthed)
	}
}

func (qs *QUICTunnelServer) handleDatagramStream(sess *quicServerConnSession, stream quicWireStream, request authorizedRequest, authorizing *resource.InboundAuthorization, reject func(byte)) {
	channelID := request.channel
	if channelID == 0 {
		return
	}
	ch := &quicServerChannel{channelID: channelID, stream: stream}
	if _, duplicate := sess.channels.LoadOrStore(channelID, ch); duplicate {
		return
	}
	defer sess.channels.CompareAndDelete(channelID, ch)
	udpConn, err := qs.security.Dial(request, qs.dialerFunc)

	if err != nil {
		reject(dialReply(err))
		return
	}
	defer udpConn.Close()

	ch.targetConn = udpConn
	ch.ready.Store(true)
	if _, err := stream.Write([]byte{0x00}); err != nil {
		return
	}
	authorizing.Accept()

	_ = stream.SetDeadline(time.Time{})

	errChan := make(chan error, 2)
	sendCtx, cancelSend := context.WithCancel(sess.conn.Context())
	defer cancelSend()
	returnWork, fallbackWork := authorizing.RetainTransport(), authorizing.RetainTransport()

	// 协程 1: UDP Target -> QUIC Datagram (回程，优先 Datagram 直通，超限透明回退 Fallback Stream)
	go func() {
		defer returnWork.Release()
		udpIO, releaseIO, err := relay.BorrowIO(udpConn)
		if err != nil {
			errChan <- err
			return
		}
		defer releaseIO()
		var prefix [4]byte
		binary.BigEndian.PutUint32(prefix[:], channelID)
		errChan <- relay.VisitPackets(udpIO, func(payload []byte) error {
			n := len(payload)
			sendErr := sess.conn.SendDatagramPartsContext(sendCtx, prefix[:], payload)
			recordDatagramSend(sendErr, n)
			if sendErr == nil {
				return nil
			}
			if sendCtx.Err() != nil {
				return sendErr
			}
			recordFallbackReason(sendErr)
			var frame [2]byte
			binary.BigEndian.PutUint16(frame[:], uint16(n))
			if _, e := stream.Write(frame[:]); e != nil {
				recordFallbackResult(0, e)
				return e
			}
			if _, e := stream.Write(payload); e != nil {
				recordFallbackResult(0, e)
				return e
			}
			recordFallbackResult(n, nil)
			return nil
		})
	}()

	// 协程 2: Fallback Stream -> UDP Target (接收客户端因超限回退发来的大包)
	go func() {
		defer fallbackWork.Release()
		udpIO, releaseIO, err := relay.BorrowIO(udpConn)
		if err != nil {
			errChan <- err
			return
		}
		defer releaseIO()
		var lenBuf [2]byte
		buf := pool.GetBuffer()
		defer pool.PutBuffer(buf)
		for {
			if _, rErr := io.ReadFull(stream, lenBuf[:]); rErr != nil {
				errChan <- rErr
				return
			}
			pktLen := int(binary.BigEndian.Uint16(lenBuf[:]))
			if pktLen > len(*buf) {
				errChan <- fmt.Errorf("oversized packet on stream: %d", pktLen)
				return
			}
			if _, rErr := io.ReadFull(stream, (*buf)[:pktLen]); rErr != nil {
				errChan <- rErr
				return
			}
			if diagnostics.Enabled.Load() {
				quicCounters.fallbackReceived.Add(1)
			}
			written, wErr := udpIO.Write((*buf)[:pktLen])
			if diagnostics.Enabled.Load() && (wErr != nil || written != pktLen) {
				quicCounters.targetWriteErrors.Add(1)
			}
			if wErr != nil {
				errChan <- wErr
				return
			}
		}
	}()

	<-errChan
	ch.closed.Store(true)
}

func (qs *QUICTunnelServer) handleStream(sess *quicServerConnSession, stream quicWireStream, authorizing *resource.InboundAuthorization, markAuthed func()) {
	defer authorizing.Release()
	replied := false
	reject := func(status byte) { _, err := stream.Write([]byte{status}); replied = err == nil }
	_ = stream.SetDeadline(time.Now().Add(EstablishmentTimeout))
	defer func() {
		if !authorizing.Accepted() && replied {
			_ = stream.CloseWrite()
		}
		_ = stream.Close()
	}()

	request, err := serverAuthorizeWithPeer(stream, qs.security, sess.fastPeer)
	if err != nil {
		reject(2)
		return
	}
	if markAuthed != nil && qs.security.AllowsPeer(request.peer) {
		markAuthed()
	}
	if request.mode == 2 {
		qs.handleDatagramStream(sess, stream, request, authorizing, reject)
		return
	}
	isUDP := request.mode == 1

	if isUDP {
		udpConn, err := qs.security.Dial(request, qs.dialerFunc)
		if err != nil {
			reject(dialReply(err))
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

	// 2. 拨号目标服务 (支持直连或通过 Outbound 代理)
	targetConn, err := qs.security.Dial(request, qs.dialerFunc)
	if err != nil {
		logrus.Debug("[QUIC Server] target connection rejected or failed")
		reject(dialReply(err))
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

func (qs *QUICTunnelServer) Close() error {
	qs.mu.Lock()
	if qs.closed {
		qs.mu.Unlock()
		return nil
	}
	qs.closed = true
	listener := qs.listener
	connections := make([]quicWire, 0, len(qs.connections)+len(qs.rustConnections))
	for conn := range qs.connections {
		connections = append(connections, nativeQUICWire{conn})
	}
	for conn := range qs.rustConnections {
		connections = append(connections, conn)
	}
	qs.mu.Unlock()
	if qs.ownsSecurity {
		qs.security.Close()
	}
	var e error
	if listener != nil {
		e = listener.Close()
	}
	if qs.rustListener != nil {
		e = qs.rustListener.Close()
	}
	for _, conn := range connections {
		conn.CloseWithError(0, "server closed")
	}
	if qs.transport != nil {
		qs.transport.Close()
	}
	if qs.udpSocket != nil {
		qs.udpSocket.Close()
	}
	return e
}

func (qs *QUICTunnelServer) SetRustQUIC(worker *RustQUIC) error {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	if qs.listener != nil || qs.rustListener != nil || qs.closed {
		return fmt.Errorf("QUIC backend must be configured before start")
	}
	qs.rust = worker
	return nil
}

func (qs *QUICTunnelServer) SetSecurity(security *ServerSecurity) error {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	if qs.listener != nil || qs.rustListener != nil || security == nil || security.Identity == nil {
		return fmt.Errorf("security must be configured before start")
	}
	if qs.ownsSecurity {
		qs.security.Close()
	}
	qs.security = security
	qs.ownsSecurity = false
	return nil
}
