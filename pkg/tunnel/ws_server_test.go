package tunnel

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"hyperrelay/pkg/resource"

	"github.com/gorilla/websocket"
)

func TestSharedWebSocketServerReclaimsUpgradedAndIncompleteConnections(t *testing.T) {
	server := testTLSServer(t, 0)
	server.inbound = resource.NewInboundBudget(4, 4, 2)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", server.listener.Addr().(*net.TCPAddr).Port)
	dial := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	for i := 0; i < 2; i++ {
		ws, _, err := dial.Dial("ws://"+addr+"/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()
	}
	if got := server.inbound.Stats().Transports; got != 2 {
		t.Fatalf("transport budget with two active upgrades: %d", got)
	}

	raw, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := fmt.Fprintf(raw, "GET /ws HTTP/1.1\r\nHost: %s\r\nConnection: keep-alive\r\n\r\n", addr); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(raw)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !resp.Close {
		t.Fatalf("failed upgrade status=%d close=%v", resp.StatusCode, resp.Close)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("failed upgrade left an idle HTTP connection: %v", err)
	}
	inboundEventually(t, func() bool { return server.inbound.Stats().Transports == 2 })

	incomplete, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer incomplete.Close()
	if _, err := io.WriteString(incomplete, "GET /ws HTTP/1.1\r\n"); err != nil {
		t.Fatal(err)
	}
	inboundEventually(t, func() bool { return server.inbound.Stats().Transports == 3 })
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	inboundEventually(t, func() bool { return server.inbound.Stats().Transports == 0 })
}
