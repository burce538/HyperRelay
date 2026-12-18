package tunnel

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/quic-go/quic-go/nativebudget"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/sirupsen/logrus"
	"github.com/xtaci/smux"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/wsutil"
)

const (
	DefaultPoolSize = 4
)

// ClientOptions expose controlled transport experiments without changing the
// normal four-slot, prewarmed, automatic Datagram behavior.
type ClientOptions struct {
	ForceUDPStream bool
	DisablePrewarm bool
	TLSSmuxV2      bool
	RustQUIC       *RustQUIC
	logicalLimit   int64
	slotBudget     *resource.OutboundBudget // private dependency injection for ownership tests
}

// Client 跨节点多路复用隧道通用客户端接口 (同时支持 TCP 流与 UDP 数据报穿透)
type Client interface {
	OpenStream(targetHost string, targetPort int) (net.Conn, error)
	OpenStreamContext(context.Context, string, int) (net.Conn, error)
	OpenPacketStream(targetHost string, targetPort int) (net.Conn, error)
	OpenPacketStreamContext(context.Context, string, int) (net.Conn, error)
	io.Closer
}

// Session 单条可多路复用的物理会话底座接口 (支持 smux.Session, quic.Conn 等)
type Session interface {
	OpenStream() (net.Conn, error)
	IsClosed() bool
	io.Closer
}

// FramedPacketConn 将底层 stream 封装为支持 2 字节长度分帧的 UDP 数据报连接
type FramedPacketConn struct {
	net.Conn
	writeMu sync.Mutex
}

func NewFramedPacketConn(conn net.Conn) *FramedPacketConn {
	return &FramedPacketConn{Conn: conn}
}

func (c *FramedPacketConn) PacketBatchMode() relay.PacketBatchMode { return relay.PacketStream }
func (c *FramedPacketConn) WritePacketBatch(packets [][]byte, scratch []byte) (int, error) {
	if len(packets) == 0 {
		return 0, nil
	}
	if len(packets) > relay.PacketBatchSize {
		return 0, errors.New("too many packets")
	}
	total, payload := 0, 0
	for _, p := range packets {
		if len(p) > 65535 {
			return 0, ErrPacketTooLarge
		}
		total += 2 + len(p)
		payload += len(p)
	}
	if total > relay.PacketBatchFrame || payload > relay.PacketBatchPayload || len(scratch) < total {
		return 0, io.ErrShortBuffer
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	offset := 0
	for _, p := range packets {
		binary.BigEndian.PutUint16(scratch[offset:], uint16(len(p)))
		copy(scratch[offset+2:], p)
		offset += 2 + len(p)
	}
	n, err := c.Conn.Write(scratch[:total])
	complete, consumed := 0, 0
	for _, p := range packets {
		consumed += 2 + len(p)
		if consumed > n {
			break
		}
		complete++
	}
	if n != total && err == nil {
		err = io.ErrShortWrite
	}
	// Any failed framed write retires this logical stream. Never append another
	// header after an incomplete frame; successfully accepted prefix is preserved.
	if err != nil {
		_ = c.Conn.Close()
	}
	return complete, err
}

func (c *FramedPacketConn) Write(b []byte) (int, error) {
	if len(b) > 65535 {
		return 0, fmt.Errorf("datagram too large: %d", len(b))
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var frame []byte
	var buf *[]byte
	if 2+len(b) <= pool.BufferSize {
		buf = pool.GetBuffer()
		defer pool.PutBuffer(buf)
		frame = (*buf)[:2+len(b)]
	} else {
		frame = make([]byte, 2+len(b))
	}

	binary.BigEndian.PutUint16(frame[0:2], uint16(len(b)))
	copy(frame[2:], b)
	n, err := c.Conn.Write(frame)
	if err != nil {
		return 0, err
	}
	if n != len(frame) {
		_ = c.Conn.Close()
		return max(0, n-2), io.ErrShortWrite
	}
	return len(b), nil
}

func (c *FramedPacketConn) Read(b []byte) (int, error) {
	var lenBuf [2]byte
	if _, err := io.ReadFull(c.Conn, lenBuf[:]); err != nil {
		return 0, err
	}
	pktLen := int(binary.BigEndian.Uint16(lenBuf[:]))
	if pktLen > len(b) {
		var tmp []byte
		var buf *[]byte
		if pktLen <= pool.BufferSize {
			buf = pool.GetBuffer()
			defer pool.PutBuffer(buf)
			tmp = (*buf)[:pktLen]
		} else {
			tmp = make([]byte, pktLen)
		}
		if _, err := io.ReadFull(c.Conn, tmp); err != nil {
			return 0, err
		}
		copy(b, tmp[:len(b)])
		return len(b), nil
	}
	if _, err := io.ReadFull(c.Conn, b[:pktLen]); err != nil {
		return 0, err
	}
	return pktLen, nil
}

// SmuxSessionWrapper 将 *smux.Session 适配为标准 Session 接口
type SmuxSessionWrapper struct {
	*smux.Session
	transport net.Conn
	version   int
	fastAuth  bool
}

func (s *SmuxSessionWrapper) SupportsFastAuth() bool {
	return s.fastAuth
}

func (s *SmuxSessionWrapper) OpenStreamContext(ctx context.Context) (net.Conn, error) {
	stream, err := s.Session.OpenStreamContext(ctx)
	if err != nil {
		return nil, err
	}
	return newManagedStream(stream), nil
}

func (s *SmuxSessionWrapper) OpenStream() (net.Conn, error) {
	return s.OpenStreamContext(context.Background())
}

func (s *SmuxSessionWrapper) IsClosed() bool {
	return s.Session.IsUnusable()
}

func (s *SmuxSessionWrapper) Close() error {
	if s.transport != nil {
		_ = s.transport.Close()
	}
	return s.Session.Close()
}

// DialSessionFunc 底层物理 Session 拨号策略函数
type DialSessionFunc func(ctx context.Context, serverAddr string, slot int) (Session, error)

// MultiSessionPool 工业级多会话环形连接池调度器
type MultiSessionPool struct {
	dialTiming, openTiming diagnostics.Timing
	nativeBudget           *nativebudget.Budget
	serverAddr             string
	poolSize               int
	dialer                 DialSessionFunc
	protocol               string
	sessions               []Session
	sessionMus             []contextMutex
	counter                uint64
	ctx                    context.Context
	cancel                 context.CancelFunc
	closed                 atomic.Bool
	closeOnce              sync.Once
	warmDone               chan struct{}
	security               *ClientSecurity
	observationID          uint64
	observed               []slotCounters
	options                ClientOptions
	slotReservation        *resource.Lease
	initErr                error
	logicalSlots           []atomic.Int64
	logicalLimit           int64
	channelMu              sync.Mutex
	channels               map[*poolChannel]struct{}
	channelWG              sync.WaitGroup
}

// NewMultiSessionPool 创建通用 Multi-Session 连接池
func NewMultiSessionPool(protocol, serverAddr string, poolSize int, dialer DialSessionFunc, options ...ClientOptions) *MultiSessionPool {
	p, err := newBoundedMultiSessionPool(protocol, serverAddr, poolSize, dialer, options...)
	if err == nil {
		return p
	}
	// Compatibility constructor has no error return. Keep an inert, bounded
	// object; public factories return the admission error before publishing it.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	close(done)
	return &MultiSessionPool{protocol: protocol, serverAddr: serverAddr, poolSize: 1, ctx: ctx, cancel: cancel, warmDone: done, initErr: err, observationID: nextPoolID.Add(1)}
}
func newBoundedMultiSessionPool(protocol, serverAddr string, poolSize int, dialer DialSessionFunc, options ...ClientOptions) (*MultiSessionPool, error) {
	if poolSize <= 0 {
		poolSize = DefaultPoolSize
	}
	var opts ClientOptions
	if len(options) > 0 {
		opts = options[0]
	}
	budget := opts.slotBudget
	if budget == nil {
		budget = resource.ProcessOutbound()
	}
	reservation, err := budget.Reserve(resource.EndpointPendingPeer("outbound", serverAddr), poolSize)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &MultiSessionPool{
		nativeBudget: nativebudget.New(nativebudget.Process, nativebudget.PoolLimit),
		protocol:     protocol,
		serverAddr:   serverAddr,
		poolSize:     poolSize,
		dialer:       dialer,
		sessions:     make([]Session, poolSize),
		sessionMus:   make([]contextMutex, poolSize),
		ctx:          ctx, cancel: cancel, warmDone: make(chan struct{}),
		observationID: nextPoolID.Add(1), observed: make([]slotCounters, poolSize),
		slotReservation: reservation,
	}
	p.logicalSlots = make([]atomic.Int64, poolSize)
	p.logicalLimit = 256
	if protocol == "quic" {
		p.logicalLimit = 100
	}
	if opts.logicalLimit > 0 {
		p.logicalLimit = opts.logicalLimit
	}
	p.channels = make(map[*poolChannel]struct{})
	for i := range p.sessionMus {
		p.sessionMus[i].gate = make(chan struct{}, 1)
	}
	if len(options) > 0 {
		p.options = options[0]
	}
	// 异步预热连接池中的所有物理连接槽位，消除冷启动握手延迟
	go func() {
		defer close(p.warmDone)
		if p.options.DisablePrewarm {
			return
		}
		ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
		defer cancel()
		for i := 0; i < poolSize; i++ {
			if ctx.Err() != nil {
				return
			}
			_, _ = p.getSession(ctx, i)
		}
	}()
	return p, nil
}

func (p *MultiSessionPool) getSession(ctx context.Context, idx int) (Session, error) {
	if p.initErr != nil {
		return nil, p.initErr
	}
	if err := p.sessionMus[idx].LockContext(ctx); err != nil {
		p.observeTimeout(idx, err)
		return nil, err
	}
	defer p.sessionMus[idx].Unlock()
	if p.closed.Load() {
		return nil, net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sess := p.sessions[idx]
	if sess != nil && !sess.IsClosed() {
		return sess, nil
	}
	if sess != nil {
		_ = sess.Close()
		p.sessions[idx] = nil
	}

	dialCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	defer cancel()
	dialCtx = nativePoolContext(dialCtx, p.nativeBudget)
	span := p.dialTiming.Begin()
	newSess, err := p.dialer(dialCtx, p.serverAddr, idx)
	span.End()
	if diagnostics.Enabled.Load() {
		p.observed[idx].dials.Add(1)
		if err != nil {
			p.observed[idx].dialErrors.Add(1)
			p.observeTimeout(idx, err)
		}
	}
	if err != nil {
		if newSess != nil {
			_ = newSess.Close()
		}
		return nil, err
	}
	if newSess == nil {
		return nil, net.ErrClosed
	}
	if p.closed.Load() || dialCtx.Err() != nil {
		_ = newSess.Close()
		if err := dialCtx.Err(); err != nil {
			return nil, err
		}
		return nil, net.ErrClosed
	}

	p.sessions[idx] = newSess
	var fields logrus.Fields
	if sess, ok := newSess.(*SmuxSessionWrapper); ok {
		fields = logrus.Fields{"smux_version": sess.version}
	}
	logrus.WithFields(fields).Infof("[%s Client Pool] Multi-Session 槽位 #%d 建立成功至 %s", strings.ToUpper(p.protocol), idx, p.serverAddr)
	return newSess, nil
}

// OpenStream 轮询选取可用 Session 并打开子流，写入目标寻址标头 (TCP 模式)
func (p *MultiSessionPool) OpenStream(targetHost string, targetPort int) (net.Conn, error) {
	return p.OpenStreamContext(context.Background(), targetHost, targetPort)
}

// OpenPacketStream 轮询选取可用 Session 并打开子流，写入目标寻址标头 (UDP 分帧或 RFC 9221 Datagram)
type datagramSession interface {
	SupportsDatagrams() bool
	OpenDatagramPacketConnContext(context.Context, string, int) (net.Conn, error)
}

func (p *MultiSessionPool) OpenPacketStream(targetHost string, targetPort int) (net.Conn, error) {
	return p.OpenPacketStreamContext(context.Background(), targetHost, targetPort)
}

func (p *MultiSessionPool) OpenPacketStreamContext(parent context.Context, targetHost string, targetPort int) (net.Conn, error) {
	if p.initErr != nil {
		return nil, p.initErr
	}
	work := p.slotReservation.Fork()
	if work == nil {
		return nil, net.ErrClosed
	}
	defer work.Release()
	ctx, cancel := p.establishmentContext(parent)
	defer cancel()
	if err := validateTarget(targetHost, targetPort); err != nil {
		return nil, err
	}
	if p.security != nil {
		ctx = context.WithValue(ctx, securityContextKey{}, p.security)
	}
	sess, slot, err := p.selectSession(ctx)
	if err != nil {
		return nil, err
	}
	published := false
	defer func() {
		if !published {
			p.logicalSlots[slot].Add(-1)
		}
	}()
	if qSess, ok := sess.(datagramSession); ok && !p.options.ForceUDPStream && qSess.SupportsDatagrams() {
		for attempt := 0; attempt < p.poolSize; attempt++ {
			conn, err := qSess.OpenDatagramPacketConnContext(ctx, targetHost, targetPort)
			if err == nil {
				if p.closed.Load() {
					_ = conn.Close()
					return nil, net.ErrClosed
				}
				out, err := p.publish(conn, slot)
				published = err == nil
				return out, err
			}
			if diagnostics.Enabled.Load() {
				quicCounters.channelInitFailures.Add(1)
			}
			p.observeOpenError(slot, err)
			if sess.IsClosed() {
				p.sessionMus[slot].Lock()
				if p.sessions[slot] == sess {
					p.sessions[slot] = nil
				}
				p.sessionMus[slot].Unlock()
				_ = sess.Close()
				if ctx.Err() == nil && !errors.Is(err, ErrTunnelAuthorization) && attempt+1 < p.poolSize {
					next, nextSlot, selectErr := p.selectSession(ctx)
					if selectErr != nil {
						return nil, selectErr
					}
					p.logicalSlots[slot].Add(-1)
					sess, slot = next, nextSlot
					if nextQ, ok := sess.(datagramSession); ok && nextQ.SupportsDatagrams() {
						qSess = nextQ
						continue
					}
					break
				}
			}
			var classified *EstablishmentError
			if ctx.Err() != nil || errors.As(err, &classified) || errors.Is(err, ErrTunnelAuthorization) {
				return nil, err
			}
			logrus.Warnf("[QUIC Client Pool] Datagram initialization failed: %v; falling back to stream", err)
			break
		}
	}
	// Preserve this logical request's selection when falling back to a stream.
	conn, err := p.openStreamOnSession(ctx, "udp", targetHost, targetPort, sess, &slot)
	if err != nil {
		return nil, err
	}
	published = true
	return conn, nil
}

func (p *MultiSessionPool) OpenStreamContext(parent context.Context, targetHost string, targetPort int) (net.Conn, error) {
	if p.initErr != nil {
		return nil, p.initErr
	}
	work := p.slotReservation.Fork()
	if work == nil {
		return nil, net.ErrClosed
	}
	defer work.Release()
	ctx, cancel := p.establishmentContext(parent)
	defer cancel()
	if err := validateTarget(targetHost, targetPort); err != nil {
		return nil, err
	}
	network := "tcp"
	if p.security != nil {
		ctx = context.WithValue(ctx, securityContextKey{}, p.security)
	}
	sess, slot, err := p.selectSession(ctx)
	if err != nil {
		return nil, stageError(StagePhysical, err)
	}
	published := false
	defer func() {
		if !published {
			p.logicalSlots[slot].Add(-1)
		}
	}()
	conn, err := p.openStreamOnSession(ctx, network, targetHost, targetPort, sess, &slot)
	published = err == nil
	return conn, err
}

func (p *MultiSessionPool) openStreamOnSession(ctx context.Context, network, targetHost string, targetPort int, sess Session, selected *int) (net.Conn, error) {
	span := p.openTiming.Begin()
	defer span.End()
	slot := *selected
	var stream net.Conn
	var err error
	for attempt := 0; attempt < p.poolSize; attempt++ {
		stream, err = openSessionStream(ctx, sess)
		if err == nil {
			break
		}
		p.observeOpenError(slot, err)
		if sess.IsClosed() {
			p.sessionMus[slot].Lock()
			if p.sessions[slot] == sess {
				p.sessions[slot] = nil
			}
			p.sessionMus[slot].Unlock()
			_ = sess.Close()
		}
		if ctx.Err() != nil || attempt+1 == p.poolSize {
			return nil, stageError(StageOpen, err)
		}
		next, nextSlot, selectErr := p.selectSession(ctx)
		if selectErr != nil {
			return nil, selectErr
		}
		p.logicalSlots[slot].Add(-1)
		sess, slot = next, nextSlot
		*selected = slot
	}

	hostBytes := []byte(targetHost)
	var header []byte
	if network == "udp" {
		// 魔数 [0xEE, 0x55, 0x00] 代表 UDP 数据报穿透流
		header = make([]byte, 6+len(hostBytes))
		header[0] = 0xEE
		header[1] = 0x55
		header[2] = 0x00
		binary.BigEndian.PutUint16(header[3:5], uint16(targetPort))
		header[5] = byte(len(hostBytes))
		copy(header[6:], hostBytes)
	} else {
		// 标准 TCP 寻址头部: [2 字节端口 BigEndian][1 字节主机名长度][主机名]
		header = make([]byte, 3+len(hostBytes))
		binary.BigEndian.PutUint16(header[0:2], uint16(targetPort))
		header[2] = byte(len(hostBytes))
		copy(header[3:], hostBytes)
	}

	err = establishConn(ctx, stream, func() error {
		if p.security != nil {
			mode := byte(0)
			if network == "udp" {
				mode = 1
			}
			var e error
			if fast, ok := sess.(interface{ SupportsFastAuth() bool }); ok && fast.SupportsFastAuth() {
				e = clientAuthorizeFast(ctx, stream, p.security, mode, 0, targetHost, targetPort)
			} else {
				e = clientAuthorize(ctx, stream, p.security, mode, 0, targetHost, targetPort)
			}
			if e != nil {
				return stageError(StageAuthorization, e)
			}
		} else {
			if n, err := stream.Write(header); err != nil {
				return fmt.Errorf("failed to write stream header: %w", err)
			} else if n != len(header) {
				return io.ErrShortWrite
			}

		}
		ack := make([]byte, 1)
		if _, err := io.ReadFull(stream, ack); err != nil {
			return stageError(StageOpen, err)
		}
		if ack[0] != 0x00 {
			return readDialReply(ack[0])
		}

		if p.closed.Load() {
			return net.ErrClosed
		}
		return nil
	})
	if err != nil {
		p.observeOpenError(slot, err)
		return nil, err
	}
	if network == "udp" {
		if diagnostics.Enabled.Load() && p.protocol == "quic" {
			quicCounters.streamOnlyChannels.Add(1)
		}
		return p.publish(NewFramedPacketConn(stream), slot)
	}
	return p.publish(stream, slot)
}

// Close 优雅回收连接池内所有底层物理长连接
func (p *MultiSessionPool) Close() error {
	p.closeOnce.Do(func() {
		defer func() {
			if p.nativeBudget == nil {
				p.slotReservation.Release()
				return
			}
			p.nativeBudget.Retire()
			timer := time.NewTimer(25 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-p.nativeBudget.Done():
				p.slotReservation.Release()
			case <-timer.C:
				go func() { <-p.nativeBudget.Done(); p.slotReservation.Release() }()
			}
		}()
		p.closed.Store(true)
		p.cancel()
		if p.initErr != nil {
			return
		}
		for i := 0; i < p.poolSize; i++ {
			p.sessionMus[i].Lock()
			if p.sessions[i] != nil {
				_ = p.sessions[i].Close()
				p.sessions[i] = nil
			}
			p.sessionMus[i].Unlock()
		}
		p.closeChannels()
		<-p.warmDone
	})
	return nil
}

// =========================================================================
// 各协议底层物理链路拨号策略工厂
// =========================================================================

func defaultSmuxConfig(contexts ...context.Context) *smux.Config {
	smuxCfg := smux.DefaultConfig()
	if len(contexts) > 0 {
		smuxCfg.NativeMemoryBudget = nativebudget.FromContext(contexts[0])
	}
	smuxCfg.MaxReceiveBuffer = 4 * 1024 * 1024
	smuxCfg.MaxStreamBuffer = 2 * 1024 * 1024
	return smuxCfg
}

// DialQUIC QUIC (UDP) 底层物理链路拨号
func DialQUIC(ctx context.Context, serverAddr string, slot int) (Session, error) {
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	budget, metadata, err := nativeQUICAdmission(nativebudget.FromContext(ctx))
	if err != nil {
		return nil, err
	}
	published := false
	defer func() {
		if !published {
			metadata.Release()
		}
	}()
	dialCtx = nativebudget.WithContext(dialCtx, budget)
	tlsConfig := clientTLSConfig(ctx, QuicALPN)
	if len(tlsConfig.Certificates) > 0 {
		tlsConfig.NextProtos = []string{QuicFastAuthALPN, QuicALPN}
	}
	quicConfig := &quic.Config{
		NativeMemoryBudget:             budget,
		EnableDatagrams:                true,
		MaxIdleTimeout:                 30 * time.Second,
		KeepAlivePeriod:                10 * time.Second,
		InitialStreamReceiveWindow:     16 * 1024 * 1024,
		MaxStreamReceiveWindow:         64 * 1024 * 1024,
		InitialConnectionReceiveWindow: 32 * 1024 * 1024,
		MaxConnectionReceiveWindow:     128 * 1024 * 1024,
	}

	conn, err := quic.DialAddr(dialCtx, serverAddr, tlsConfig, quicConfig)
	if err != nil {
		return nil, fmt.Errorf("quic dial to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	context.AfterFunc(conn.Context(), metadata.Release)
	published = true
	return NewQuicSessionWrapper(conn), nil
}

// DialTLS TLS 1.3 (TCP) 加密链路拨号 (tls_simple / tls)
func DialTLS(ctx context.Context, serverAddr string, slot int) (Session, error) {
	return dialTLS(ctx, serverAddr, slot, false)
}

func dialTLS(ctx context.Context, serverAddr string, slot int, enableV2 bool) (Session, error) {
	ctx, cancel := context.WithTimeout(ctx, EstablishmentTimeout)
	defer cancel()
	dialer := net.Dialer{Timeout: 5 * time.Second, Control: tunnelTCPControl}
	rawConn, err := dialer.DialContext(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, fmt.Errorf("dial tls raw tcp to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	if tcpConn, ok := rawConn.(*net.TCPConn); ok {
		_ = tcpConn.SetNoDelay(true)
	}

	tlsConfig := clientTLSConfig(ctx, tlsTunnelALPN)
	tlsConfig.NextProtos = tlsClientALPNs(enableV2, len(tlsConfig.Certificates) > 0)
	tlsConn := tls.Client(rawConn, tlsConfig)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("tls handshake to %s (slot %d) failed: %w", serverAddr, slot, err)
	}

	config := defaultSmuxConfig(ctx)
	configureTLSSmux(config, tlsConn)
	sess, err := smux.Client(tlsConn, config)
	if err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("smux client init to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	return newSmuxSession(sess, rawConn, config.Version, tlsFastAuthNegotiated(tlsConn.ConnectionState())), nil
}

// DialHTTPPlaintext 内网明文 TCP 链路拨号 (http)
func DialHTTPPlaintext(ctx context.Context, serverAddr string, slot int) (Session, error) {
	ctx, cancel := context.WithTimeout(ctx, EstablishmentTimeout)
	defer cancel()
	dialer := net.Dialer{Timeout: 5 * time.Second, Control: tunnelTCPControl}
	rawConn, err := dialer.DialContext(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, fmt.Errorf("dial http plaintext tcp to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	if tcpConn, ok := rawConn.(*net.TCPConn); ok {
		_ = tcpConn.SetNoDelay(true)
	}

	config := defaultSmuxConfig(ctx)
	sess, err := smux.Client(withTCPVectorWrites(rawConn, rawConn), config)
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("smux plaintext init to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	// The shared server listener waits for a protocol byte. The first periodic
	// heartbeat is too late to reliably satisfy its establishment deadline.
	if err := sess.PrimeContext(ctx); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("smux plaintext prime to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	return newSmuxSession(sess, rawConn, config.Version), nil
}

// DialWS WebSocket 链路拨号 (ws)
func DialWS(ctx context.Context, serverAddr string, slot int) (Session, error) {
	ctx, cancel := context.WithTimeout(ctx, EstablishmentTimeout)
	defer cancel()
	wsURL := fmt.Sprintf("ws://%s/tunnel", serverAddr)
	// Match the existing smux frame payload; do not enlarge control-plane or
	// server buffers. Four physical slots retain about 128 KiB of write storage.
	ws, _, err := wsutil.DialContextWithWriteBuffer(ctx, wsURL, 32*1024)
	if err != nil {
		return nil, fmt.Errorf("dial ws to %s (slot %d) failed: %w", serverAddr, slot, err)
	}

	if tcp, ok := ws.UnderlyingConn().(*net.TCPConn); ok {
		tuneTunnelTCPWriteQueue(tcp)
	}
	rawConn := NewWsConnWrapper(ws)
	config := defaultSmuxConfig(ctx)
	sess, err := smux.Client(rawConn, config)
	if err != nil {
		_ = ws.Close()
		return nil, fmt.Errorf("smux ws init to %s (slot %d) failed: %w", serverAddr, slot, err)
	}
	return newSmuxSession(sess, rawConn, config.Version), nil
}

// =========================================================================
// 统一客户端工厂入口
// =========================================================================

// NewClient 统一协议工厂：根据 protocol 创建具备 Multi-Session 连接池的客户端
func NewClient(protocol, serverAddr string, poolSize int, trust ...*ClientSecurity) (Client, error) {
	return NewClientWithOptions(protocol, serverAddr, poolSize, ClientOptions{}, trust...)
}

func NewClientWithOptions(protocol, serverAddr string, poolSize int, options ClientOptions, trust ...*ClientSecurity) (Client, error) {
	var security *ClientSecurity
	if len(trust) > 0 {
		if trust[0] != nil {
			snapshot := *trust[0]
			security = &snapshot
		}
		if security == nil || security.Identity == nil {
			return nil, ErrTunnelAuthorization
		}
		if _, e := ParsePublicKey(security.Peer); e != nil {
			return nil, e
		}
		if (strings.EqualFold(protocol, "http") || strings.EqualFold(protocol, "ws")) && (!security.AllowPlaintext || !PrivateAddress(serverAddr)) {
			return nil, ErrTunnelAuthorization
		}
	}
	wrap := func(proto string, dial DialSessionFunc) (*MultiSessionPool, error) {
		secureDial := func(ctx context.Context, addr string, slot int) (Session, error) {
			if security != nil {
				ctx = context.WithValue(ctx, securityContextKey{}, security)
			}
			return dial(ctx, addr, slot)
		}
		pool, err := newBoundedMultiSessionPool(proto, serverAddr, poolSize, secureDial, options)
		if err != nil {
			return nil, err
		}
		pool.security = security
		return pool, nil
	}
	proto := strings.ToLower(protocol)
	switch proto {
	case "quic":
		if poolSize <= 0 {
			poolSize = DefaultPoolSize
		}
		if options.RustQUIC != nil {
			if security == nil {
				return nil, ErrTunnelAuthorization
			}
			return wrap("quic", options.RustQUIC.dial)
		}
		return wrap("quic", DialQUIC)
	case "tls_simple", "tls", "smux":
		if options.TLSSmuxV2 {
			return wrap(proto, func(ctx context.Context, address string, slot int) (Session, error) {
				return dialTLS(ctx, address, slot, true)
			})
		}
		return wrap(proto, DialTLS)
	case "http":
		return wrap("http", DialHTTPPlaintext)
	case "ws":
		return wrap("ws", DialWS)
	default:
		return nil, fmt.Errorf("unsupported tunnel protocol: %s", protocol)
	}
}

func newSmuxSession(session *smux.Session, transport net.Conn, version int, fastAuth ...bool) *SmuxSessionWrapper {
	fast := len(fastAuth) > 0 && fastAuth[0]
	wrapper := &SmuxSessionWrapper{Session: session, transport: transport, version: version, fastAuth: fast}
	go func() {
		select {
		case <-session.CloseChan():
			return
		case <-session.ReadFailureChan():
		case <-session.WriteFailureChan():
		case <-session.ProtocolFailureChan():
		}
		_ = wrapper.Close()
	}()
	return wrapper
}
