package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/pool"
)

var datagramReceiveBudget = pool.NewByteBudget(64 * 1024 * 1024)

const (
	MagicUDPStream   = 0x00 // 兼容历史基于 Stream 的分帧 UDP 穿透
	MagicUDPDatagram = 0x02 // RFC 9221 原生 Datagram + Stream 回退通道
)

// QuicSessionWrapper 将 *quic.Conn 封装为既支持 Stream 又支持原生 RFC 9221 Datagram 的物理会话
type QuicSessionWrapper struct {
	conn           quicWire
	fastAuth       bool
	channels       sync.Map // map[uint32]*QuicDatagramConn
	channelCounter uint32
	dgOnce         sync.Once
}

func NewQuicSessionWrapper(conn *quic.Conn) *QuicSessionWrapper {
	w := newQUICSession(nativeQUICWire{conn})
	w.fastAuth = conn.ConnectionState().TLS.NegotiatedProtocol == QuicFastAuthALPN
	return w
}

func (q *QuicSessionWrapper) SupportsFastAuth() bool {
	return q.fastAuth
}

func newQUICSession(conn quicWire) *QuicSessionWrapper {
	return &QuicSessionWrapper{
		conn: conn,
	}
}

func (q *QuicSessionWrapper) OpenStream() (net.Conn, error) {
	return q.OpenStreamContext(context.Background())
}

func (q *QuicSessionWrapper) OpenStreamContext(ctx context.Context) (net.Conn, error) {
	return q.conn.Open(ctx)
}

func (q *QuicSessionWrapper) SupportsDatagrams() bool {
	return q.conn.SupportsDatagrams()
}

func (q *QuicSessionWrapper) receiveDatagramLoop() {
	ctx := q.conn.Context()
	for {
		data, err := q.conn.ReceiveDatagram(ctx)
		if err != nil {
			break
		}
		if len(data) < 4 {
			continue
		}
		chID := binary.BigEndian.Uint32(data[0:4])
		if diagnostics.Enabled.Load() {
			quicCounters.datagramReceived.Add(1)
		}
		if val, ok := q.channels.Load(chID); ok {
			dgConn := val.(*QuicDatagramConn)
			dgConn.enqueuePacket(data, true)
		} else if diagnostics.Enabled.Load() {
			quicCounters.unknownChannels.Add(1)
		}
	}
}

// OpenDatagramPacketConn 打开一个 RFC 9221 原生 Datagram 伴随流连接 (兼具 Stream 容错降级能力)
func (q *QuicSessionWrapper) OpenDatagramPacketConn(targetHost string, targetPort int) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), EstablishmentTimeout)
	defer cancel()
	return q.OpenDatagramPacketConnContext(ctx, targetHost, targetPort)
}

func (q *QuicSessionWrapper) OpenDatagramPacketConnContext(ctx context.Context, targetHost string, targetPort int) (net.Conn, error) {
	if err := validateTarget(targetHost, targetPort); err != nil {
		return nil, err
	}
	q.dgOnce.Do(func() {
		go q.receiveDatagramLoop()
	})

	stream, err := q.conn.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open datagram control stream failed: %w", err)
	}

	chID := atomic.AddUint32(&q.channelCounter, 1)
	if chID == 0 {
		chID = atomic.AddUint32(&q.channelCounter, 1)
	}

	hostBytes := []byte(targetHost)
	// 协议格式: [0xEE, 0x55, 0x02][channelID: 4B][port: 2B][hostLen: 1B][host]
	header := make([]byte, 10+len(hostBytes))
	header[0] = 0xEE
	header[1] = 0x55
	header[2] = MagicUDPDatagram
	binary.BigEndian.PutUint32(header[3:7], chID)
	binary.BigEndian.PutUint16(header[7:9], uint16(targetPort))
	header[9] = byte(len(hostBytes))
	copy(header[10:], hostBytes)

	err = establishConn(ctx, stream, func() error {
		if security, _ := ctx.Value(securityContextKey{}).(*ClientSecurity); security != nil {
			var e error
			if q.fastAuth {
				e = clientAuthorizeFast(ctx, stream, security, 2, chID, targetHost, targetPort)
			} else {
				e = clientAuthorize(ctx, stream, security, 2, chID, targetHost, targetPort)
			}
			if e != nil {
				return stageError(StageAuthorization, e)
			}
		} else {
			if n, err := stream.Write(header); err != nil {
				return err
			} else if n != len(header) {
				return io.ErrShortWrite
			}
		}
		var resp [1]byte
		if _, err := io.ReadFull(stream, resp[:]); err != nil {
			return err
		}
		if resp[0] != 0 {
			return readDialReply(resp[0])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	writeCtx, writeCancel := context.WithCancel(q.conn.Context())
	dgConn := &QuicDatagramConn{
		channelID:     chID,
		conn:          q.conn,
		stream:        stream,
		session:       q,
		recvQueue:     make(chan pool.Packet, 128),
		receiveBudget: pool.NewByteBudget(4 * 1024 * 1024),
		writeCtx:      writeCtx,
		writeCancel:   writeCancel,
	}
	q.channels.Store(chID, dgConn)

	// 启动回程超限包流读取循环
	go dgConn.readFallbackStreamLoop()

	return dgConn, nil
}

func (q *QuicSessionWrapper) IsClosed() bool {
	select {
	case <-q.conn.Context().Done():
		return true
	default:
		return false
	}
}

func (q *QuicSessionWrapper) Close() error {
	return q.conn.CloseWithError(0, "session closed")
}

// QuicDatagramConn 满足标准 net.Conn 接口的 RFC 9221 Datagram 连接
type QuicDatagramConn struct {
	channelID       uint32
	conn            quicWire
	stream          quicWireStream
	session         *QuicSessionWrapper
	recvQueue       chan pool.Packet
	closed          atomic.Bool
	closeOnce       sync.Once
	writeMu         sync.Mutex
	deliveryMu      sync.RWMutex
	deadlineMu      sync.Mutex
	readDeadline    time.Time
	writeDeadline   time.Time
	writeCtx        context.Context
	writeCancel     context.CancelFunc
	deadlineChanged chan struct{}
	receiveSlots    pool.QueueSlots
	receiveBudget   *pool.ByteBudget
	receiveDrops    atomic.Uint64
}

func (c *QuicDatagramConn) deliverPacket(payload []byte) {
	c.enqueuePacket(payload, false)
}

func (c *QuicDatagramConn) enqueuePacket(data []byte, hasChannelID bool) {
	c.deliveryMu.RLock()
	defer c.deliveryMu.RUnlock()
	if c.closed.Load() {
		return
	}
	if !c.receiveSlots.TryAcquire(cap(c.recvQueue)) {
		c.receiveDrops.Add(1)
		if diagnostics.Enabled.Load() {
			quicCounters.receiveDrops.Add(1)
		}
		return
	}
	var pkt pool.Packet
	var ok bool
	if hasChannelID {
		pkt, ok = pool.AdoptPacket(data, 4, datagramReceiveBudget, c.receiveBudget)
	} else {
		pkt, ok = pool.CopyPacket(data, datagramReceiveBudget, c.receiveBudget)
	}
	if !ok {
		c.receiveSlots.Release()
		c.receiveDrops.Add(1)
		if diagnostics.Enabled.Load() {
			quicCounters.receiveDrops.Add(1)
		}
		return
	}
	select {
	case c.recvQueue <- pkt:
	default:
		c.receiveSlots.Release()
		pkt.Release()
		c.receiveDrops.Add(1)
		if diagnostics.Enabled.Load() {
			quicCounters.receiveDrops.Add(1)
		}
		// 接收队列满，丢包保护
	}
}

func (c *QuicDatagramConn) readFallbackStreamLoop() {
	var lenBuf [2]byte
	buf := pool.GetBuffer()
	defer pool.PutBuffer(buf)

	for {
		if _, err := io.ReadFull(c.stream, lenBuf[:]); err != nil {
			break
		}
		pktLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		if pktLen > len(*buf) {
			break
		}
		if _, err := io.ReadFull(c.stream, (*buf)[:pktLen]); err != nil {
			break
		}
		c.deliverPacket((*buf)[:pktLen])
		if diagnostics.Enabled.Load() {
			quicCounters.fallbackReceived.Add(1)
		}
	}
	_ = c.Close()
}

func (c *QuicDatagramConn) Write(b []byte) (int, error) {
	if len(b) > 65535 {
		return 0, fmt.Errorf("datagram too large")
	}
	c.deadlineMu.Lock()
	expired := !c.writeDeadline.IsZero() && !time.Now().Before(c.writeDeadline)
	c.deadlineMu.Unlock()
	if expired {
		return 0, os.ErrDeadlineExceeded
	}
	if c.closed.Load() {
		return 0, io.ErrClosedPipe
	}

	// Datagram avoids stream ordering; congestion and send-queue waits still apply.
	var prefix [4]byte
	var sendErr error
	if len(b) <= pool.BufferSize-len(prefix) {
		binary.BigEndian.PutUint32(prefix[:], c.channelID)
		err := c.sendDatagram(prefix[:], b)
		sendErr = err
		recordDatagramSend(err, len(b))
		if err == nil {
			return len(b), nil
		}
		if errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrDeadlineExceeded) {
			return 0, err // Cancellation/deadline must not start a fallback write.
		}

		// 检查连接是否断开
		if c.conn.Context().Err() != nil {
			return 0, io.ErrClosedPipe
		}
	}
	recordFallbackReason(sendErr)

	// 2. 超限包降级策略 (PMTU Fallback): 报文超过单帧容量或 Datagram 拥塞时，透明写入 Fallback Stream 进行分段传输
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(b)))
	if _, err := c.stream.Write(lenBuf[:]); err != nil {
		recordFallbackResult(0, err)
		return 0, err
	}
	n, err := c.stream.Write(b)
	if err == nil && n != len(b) {
		recordFallbackResult(0, io.ErrShortWrite)
	} else {
		recordFallbackResult(n, err)
	}
	if err != nil {
		return 0, err
	}
	return n, nil
}

// A deadline change retires the old wait context. Queue admission returns an
// error only before admission, so retrying that generation cannot duplicate a
// Datagram. No detached sender or buffer survives a cancelled Write.
func (c *QuicDatagramConn) sendDatagram(prefix, payload []byte) error {
	for {
		c.deadlineMu.Lock()
		ctx := c.writeCtx
		c.deadlineMu.Unlock()
		if c.closed.Load() {
			return io.ErrClosedPipe
		}
		err := c.conn.SendDatagramPartsContext(ctx, prefix, payload)
		if err == nil {
			return nil
		}
		c.deadlineMu.Lock()
		changed := ctx != c.writeCtx
		c.deadlineMu.Unlock()
		if c.closed.Load() {
			return io.ErrClosedPipe
		}
		if changed && c.conn.Context().Err() == nil {
			continue
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return os.ErrDeadlineExceeded
		}
		return err
	}
}

func (c *QuicDatagramConn) Read(b []byte) (int, error) {
	for {
		if c.closed.Load() {
			return 0, io.EOF
		}
		c.deadlineMu.Lock()
		if c.deadlineChanged == nil {
			c.deadlineChanged = make(chan struct{})
		}
		deadline, changed := c.readDeadline, c.deadlineChanged
		c.deadlineMu.Unlock()
		var timeout <-chan time.Time
		var timer *time.Timer
		if !deadline.IsZero() {
			if !time.Now().Before(deadline) {
				return 0, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(time.Until(deadline))
			timeout = timer.C
		}
		select {
		case pkt, ok := <-c.recvQueue:
			if timer != nil {
				timer.Stop()
			}
			if !ok {
				return 0, io.EOF
			}
			c.receiveSlots.Release()
			n := copy(b, pkt.Bytes())
			pkt.Release()
			return n, nil
		case <-c.stream.Context().Done():
			if timer != nil {
				timer.Stop()
			}
			return 0, io.EOF
		case <-timeout:
			return 0, os.ErrDeadlineExceeded
		case <-changed:
			if timer != nil {
				timer.Stop()
			}
		}
	}
}

func (c *QuicDatagramConn) Close() error {
	c.closeOnce.Do(func() {
		c.deliveryMu.Lock()
		c.closed.Store(true)
		c.deadlineMu.Lock()
		c.writeCancel()
		c.deadlineMu.Unlock()
		c.session.channels.Delete(c.channelID)
		_ = c.stream.Close()
		close(c.recvQueue)
		c.deliveryMu.Unlock()
		for packet := range c.recvQueue {
			c.receiveSlots.Release()
			packet.Release()
		}
	})
	return nil
}

func (c *QuicDatagramConn) LocalAddr() net.Addr {
	return c.conn.LocalAddr()
}

func (c *QuicDatagramConn) RemoteAddr() net.Addr {
	return c.conn.RemoteAddr()
}

func (c *QuicDatagramConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *QuicDatagramConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	if c.deadlineChanged != nil {
		close(c.deadlineChanged)
	}
	c.deadlineChanged = make(chan struct{})
	c.deadlineMu.Unlock()
	return nil
}

func (c *QuicDatagramConn) SetWriteDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.writeDeadline = t
	c.writeCancel()
	if t.IsZero() {
		c.writeCtx, c.writeCancel = context.WithCancel(c.conn.Context())
	} else {
		c.writeCtx, c.writeCancel = context.WithDeadline(c.conn.Context(), t)
	}
	if c.closed.Load() {
		c.writeCancel()
	}
	err := c.stream.SetWriteDeadline(t)
	c.deadlineMu.Unlock()
	return err
}
