package tunnel

import (
	"context"
	"io"
	"net"
	"sync"

	"github.com/xtaci/smux"
)

// Closing a rule aborts its streams; it must not wait for FIN delivery on a
// broken/congested shared transport. Clean EOF still uses an ordered FIN.
type managedStream struct {
	net.Conn
	stream *smux.Stream
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
}

func newManagedStream(stream *smux.Stream) *managedStream {
	ctx, cancel := context.WithCancel(context.Background())
	return &managedStream{Conn: stream, stream: stream, ctx: ctx, cancel: cancel}
}
func (c *managedStream) Close() error {
	c.once.Do(func() { c.cancel(); abortStream(c.stream) })
	return nil
}
func (c *managedStream) CloseWrite() error { return c.stream.CloseWriteContext(c.ctx) }

func (c *managedStream) Write(b []byte) (int, error) { return c.stream.WriteContext(c.ctx, b) }
func (c *managedStream) StreamWriteSize() int        { return c.stream.StreamWriteSize() }

type streamReadReceipt struct {
	io.Writer
	onRead func(int)
}

func (w streamReadReceipt) Write(b []byte) (int, error) {
	if w.onRead != nil {
		w.onRead(len(b))
	}
	return w.Writer.Write(b)
}

func (c *managedStream) CopyStreamTo(dst io.Writer, onRead func(int)) (int64, error, bool) {
	if err := c.ctx.Err(); err != nil {
		return 0, err, true
	}
	n, err := c.stream.WriteTo(streamReadReceipt{Writer: dst, onRead: onRead})
	return n, err, true
}
