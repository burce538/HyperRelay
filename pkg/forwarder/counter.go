package forwarder

import (
	"context"
	"io"
	"net"
	"sync/atomic"

	"hyperrelay/pkg/limiter"
	"hyperrelay/pkg/relay"
)

// CountingConn 实时统计读写字节数的网络连接包装器
type CountingConn struct {
	net.Conn
	bytesRead    uint64
	bytesWritten uint64
	onRead       func(n uint64)
	onWrite      func(n uint64)
}

// NewWriteCountingConn counts bytes accepted by the destination Write. Reading
// from a source alone does not establish that its payload was forwarded.
func NewWriteCountingConn(conn net.Conn, onWrite func(uint64)) *CountingConn {
	return &CountingConn{Conn: conn, onWrite: onWrite}
}

func NewCountingConn(conn net.Conn, onRead func(n uint64)) *CountingConn {
	return &CountingConn{
		Conn:   conn,
		onRead: onRead,
	}
}

func (c *CountingConn) Read(b []byte) (n int, err error) {
	n, err = c.Conn.Read(b)
	if n > 0 {
		atomic.AddUint64(&c.bytesRead, uint64(n))
		if c.onRead != nil {
			c.onRead(uint64(n))
		}
	}
	return n, err
}

func (c *CountingConn) Write(b []byte) (n int, err error) {
	n, err = c.Conn.Write(b)
	if n > 0 {
		atomic.AddUint64(&c.bytesWritten, uint64(n))
		if c.onWrite != nil {
			c.onWrite(uint64(n))
		}
	}
	return n, err
}

func (c *CountingConn) CloseWrite() error { return relay.CloseWrite(c.Conn) }

// tcpWriteMeter keeps only the write-side business-byte receipt. The generic
// CountingConn API retains its cumulative counters for other callers.
type tcpWriteMeter struct {
	net.Conn
	onWrite func(uint64)
}

func (c *tcpWriteMeter) Write(b []byte) (int, error) {
	return writeTCPReceipt(c.Conn, b, c.onWrite)
}

func writeTCPReceipt(dst io.Writer, b []byte, onWrite func(uint64)) (int, error) {
	n, err := dst.Write(b)
	if n > 0 && onWrite != nil {
		onWrite(uint64(n))
	}
	return n, err
}

func (c *tcpWriteMeter) CloseWrite() error    { return relay.CloseWrite(c.Conn) }
func (c *tcpWriteMeter) StreamWriteSize() int { return relay.StreamWriteSize(c.Conn) }
func (c *tcpWriteMeter) CopyStreamTo(dst io.Writer, onRead func(int)) (int64, error, bool) {
	if target, ok := dst.(*tcpWriteMeter); ok && onRead == nil && isDirectTCPIO(c.Conn) && isDirectTCPIO(target.Conn) {
		n, err := relay.CopyDirectTCP(dst, c)
		return n, err, true
	}
	return relay.CopyStreamSource(dst, c.Conn, onRead)
}

func isDirectTCPIO(conn net.Conn) bool {
	if view, ok := conn.(*relay.WorkerIO); ok && view.Check == nil {
		conn = view.Conn
	}
	_, ok := conn.(*net.TCPConn)
	return ok
}

// Build the client or target relay endpoint once, after borrowing the worker's
// I/O view. A limited endpoint handles the write receipt itself.
func newTCPRelayConn(ctx context.Context, conn net.Conn, policy *RulePolicy, onWrite func(uint64)) net.Conn {
	if policy.hasBandwidthLimit() {
		return newRateLimitedConn(ctx, conn, policy.WaitN, onWrite)
	}
	return &tcpWriteMeter{Conn: conn, onWrite: onWrite}
}

// RateLimitedConn 速率限制连接包装器
type RateLimitedConn struct {
	net.Conn
	wait    func(context.Context, int) error
	onWrite func(uint64)
	ctx     context.Context
	cancel  context.CancelFunc
}

func NewRateLimitedConn(c net.Conn, l *limiter.BandwidthLimiter) *RateLimitedConn {
	return NewRateLimitedConnContext(context.Background(), c, l)
}

func NewRateLimitedConnContext(parent context.Context, c net.Conn, l *limiter.BandwidthLimiter) *RateLimitedConn {
	var wait func(context.Context, int) error
	if l != nil {
		wait = l.WaitN
	}
	return newRateLimitedConn(parent, c, wait, nil)
}

func newRateLimitedConn(parent context.Context, c net.Conn, wait func(context.Context, int) error, onWrite func(uint64)) *RateLimitedConn {
	ctx, cancel := context.WithCancel(parent)
	return &RateLimitedConn{Conn: c, wait: wait, onWrite: onWrite, ctx: ctx, cancel: cancel}
}

func (r *RateLimitedConn) Read(b []byte) (n int, err error) {
	n, err = r.Conn.Read(b)
	if n > 0 && r.wait != nil {
		if waitErr := r.wait(r.ctx, n); waitErr != nil {
			return 0, waitErr
		}
	}
	return n, err
}

func (r *RateLimitedConn) Write(b []byte) (n int, err error) {
	if len(b) > 0 && r.wait != nil {
		if err := r.wait(r.ctx, len(b)); err != nil {
			return 0, err
		}
	}
	return writeTCPReceipt(r.Conn, b, r.onWrite)
}

func (r *RateLimitedConn) CloseWrite() error { return relay.CloseWrite(r.Conn) }

// RelayStreams 复用 TCP 复制缓冲，并保留包装器计费、限速与半关闭语义。
func RelayStreams(c1, c2 net.Conn) {
	relay.Streams(c1, c2)
}

func (r *RateLimitedConn) Close() error { r.cancel(); return r.Conn.Close() }
