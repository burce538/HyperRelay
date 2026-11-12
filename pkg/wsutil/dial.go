package wsutil

import (
	"context"
	"net"
	"net/http"

	"github.com/gorilla/websocket"
)

// DialContext also interrupts an HTTP Upgrade read after TCP connected.
// Cancellation owns the raw socket only until the handshake completes.
func DialContext(ctx context.Context, url string) (*websocket.Conn, *http.Response, error) {
	return dialContext(ctx, url, 0)
}

// DialContextWithWriteBuffer changes only the outbound message buffer. It keeps
// masking, compression defaults, and handshake cancellation identical to DialContext.
func DialContextWithWriteBuffer(ctx context.Context, url string, size int) (*websocket.Conn, *http.Response, error) {
	return dialContext(ctx, url, size)
}

func dialContext(ctx context.Context, url string, writeBufferSize int) (*websocket.Conn, *http.Response, error) {
	dialer := *websocket.DefaultDialer
	if writeBufferSize > 0 {
		dialer.WriteBufferSize = writeBufferSize
	}
	var stop func() bool
	var done chan struct{}
	dialer.NetDialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		conn, err := d.DialContext(dialCtx, network, addr)
		if err == nil {
			done = make(chan struct{})
			stop = context.AfterFunc(ctx, func() { _ = conn.Close(); close(done) })
		}
		return conn, err
	}
	conn, response, err := dialer.DialContext(ctx, url, nil)
	if stop != nil && !stop() {
		<-done
	}
	if ctx.Err() != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, response, ctx.Err()
	}
	return conn, response, err
}
