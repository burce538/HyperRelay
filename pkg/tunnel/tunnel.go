package tunnel

import (
	"io"
	"time"

	"github.com/gorilla/websocket"
)

// WsConnWrapper 包装 websocket.Conn 为标准 net.Conn 以便 smux 在其上运行
type WsConnWrapper struct {
	*websocket.Conn
	reader io.Reader
}

func NewWsConnWrapper(ws *websocket.Conn) *WsConnWrapper {
	return &WsConnWrapper{Conn: ws}
}

func (w *WsConnWrapper) Read(b []byte) (n int, err error) {
	for {
		if w.reader != nil {
			n, err = w.reader.Read(b)
			if err == io.EOF {
				w.reader = nil
				if n > 0 {
					return n, nil
				}
				continue
			}
			return n, err
		}

		_, reader, err := w.Conn.NextReader()
		if err != nil {
			return 0, err
		}
		w.reader = reader
	}
}

func (w *WsConnWrapper) Write(b []byte) (n int, err error) {
	// Gorilla has a single-frame fast path on uncompressed server writes.
	// A failed message has no known successful payload prefix. The smux sender
	// treats the physical connection as failed and must not replay the message.
	if err := w.Conn.WriteMessage(websocket.BinaryMessage, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (w *WsConnWrapper) SetDeadline(t time.Time) error {
	_ = w.Conn.SetReadDeadline(t)
	return w.Conn.SetWriteDeadline(t)
}

// NewTunnelClient 兼容旧版调用的 WebSocket 客户端构造函数
func NewTunnelClient(serverAddr string) (Client, error) {
	return NewClient("ws", serverAddr, DefaultPoolSize)
}

// TunnelServer retains the old constructor while using the authenticated server.
type TunnelServer struct{ inner *TLSTunnelServer }

func NewTunnelServer(port int) *TunnelServer { return &TunnelServer{inner: NewTLSTunnelServer(port)} }
func (ts *TunnelServer) Start() error        { return ts.inner.Start() }
func (ts *TunnelServer) Close() error        { return ts.inner.Close() }
func (ts *TunnelServer) SetSecurity(security *ServerSecurity) error {
	return ts.inner.SetSecurity(security)
}
