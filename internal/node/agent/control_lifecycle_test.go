package agent

import (
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestOldConnectionCannotWriteToReplacement(t *testing.T) {
	a := NewAgent(NodeConfig{StateDir: t.TempDir()})
	defer a.Stop()
	current, old := &websocket.Conn{}, &websocket.Conn{}
	a.conn = current
	if err := a.writeTo(old, websocket.TextMessage, []byte("old")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("old connection accepted: %v", err)
	}
	a.conn = nil // Dummy connections have no socket to close.
}

func TestStopCancelsControlHandshakeAndIsIdempotent(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := listener.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	a := NewAgent(NodeConfig{StateDir: t.TempDir(), TrustPrivateNetwork: true, MasterURL: "http://" + listener.Addr().String(), Token: "test"})
	done := make(chan struct{})
	go func() { a.Start(); close(done) }()
	select {
	case conn := <-accepted:
		defer conn.Close()
	case <-time.After(time.Second):
		t.Fatal("handshake not started")
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); a.Stop() }()
	}
	wg.Wait()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop did not cancel control handshake")
	}
}
