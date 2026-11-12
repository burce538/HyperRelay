package tunnel

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTC04WebSocketMessagesPreserveDuplexByteStream(t *testing.T) {
	serverDone := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer ws.Close()
		c := NewWsConnWrapper(ws)
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, err = io.Copy(c, c)
		serverDone <- err
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := NewWsConnWrapper(ws)
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	for _, size := range []int{0, 1, 32776, 65552} {
		want := bytes.Repeat([]byte{byte(size + 7)}, size)
		if n, err := c.Write(want); n != len(want) || err != nil {
			t.Fatalf("send %d: %d %v", size, n, err)
		}
		got := make([]byte, size)
		if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("echo %d: %v", size, err)
		}
	}
	_ = c.Close()
	if n, err := c.Write([]byte("closed")); n != 0 || err == nil {
		t.Fatalf("failed WS write reported success: %d %v", n, err)
	}
	select {
	case <-serverDone:
	case <-time.After(3 * time.Second):
		t.Fatal("WS reader retained after close")
	}
}
