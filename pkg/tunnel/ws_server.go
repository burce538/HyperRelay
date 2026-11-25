package tunnel

import (
	"context"
	"net"
	"net/http"
	"sync"

	"hyperrelay/pkg/resource"

	"github.com/gorilla/websocket"
)

var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// The accept channel transfers ownership directly to net/http. There is no
// backlog to drain when the tunnel closes.
type wsTunnelListener struct {
	address net.Addr
	accept  chan net.Conn
	done    chan struct{}
	once    sync.Once
}

func (l *wsTunnelListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.accept:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *wsTunnelListener) Addr() net.Addr { return l.address }

func (l *wsTunnelListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

type wsTunnelConn struct {
	*PeekConn
	server    *TLSTunnelServer
	admission *resource.InboundTransport
	once      sync.Once
}

func (c *wsTunnelConn) Close() error {
	var err error
	c.once.Do(func() { err = c.server.releaseIncoming(c.PeekConn.Conn, c.admission) })
	return err
}

type wsAdmissionKey struct{}

func (ts *TLSTunnelServer) dispatchWebSocket(conn *PeekConn, admission *resource.InboundTransport) bool {
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		return false
	}
	if ts.wsListener == nil {
		ts.wsListener = &wsTunnelListener{
			address: conn.LocalAddr(), accept: make(chan net.Conn), done: make(chan struct{}),
		}
		go ts.serveWebSockets(ts.wsListener)
	}
	listener := ts.wsListener
	ts.mu.Unlock()

	select {
	case listener.accept <- &wsTunnelConn{PeekConn: conn, server: ts, admission: admission}:
		return true
	case <-listener.done:
		return false
	}
}

func (ts *TLSTunnelServer) serveWebSockets(listener *wsTunnelListener) {
	server := &http.Server{
		ReadHeaderTimeout: EstablishmentTimeout,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, wsAdmissionKey{}, conn.(*wsTunnelConn).admission)
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := wsUpgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			admission := r.Context().Value(wsAdmissionKey{}).(*resource.InboundTransport)
			work := admission.Retain()
			defer work.Release()
			ts.serveSmux(NewWsConnWrapper(ws), admission)
		}),
	}
	// A failed upgrade gets one HTTP response and then releases its transport.
	// Upgraded sockets are closed through their smux owner or the tunnel's
	// tracked raw connections, since net/http no longer owns them.
	server.SetKeepAlivesEnabled(false)
	_ = server.Serve(listener)
}
