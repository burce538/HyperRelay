//go:build rustinterop

package tunnel

import (
	"bytes"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
)

func TestRustQUICUDPInterop(t *testing.T) {
	binary := os.Getenv("NYANPASS_RUST_NODE")
	if binary == "" {
		t.Fatal("set NYANPASS_RUST_NODE to the Linux Rust binary")
	}
	previous := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(previous)
	for _, ingress := range []string{"go", "rust"} {
		for _, egress := range []string{"go", "rust"} {
			for _, mode := range []string{"auto", "stream"} {
				t.Run(ingress+"-to-"+egress+"/"+mode, func(t *testing.T) {
					testRustUDPPath(t, binary, ingress, egress, mode)
				})
			}
		}
	}
}

func testRustUDPPath(t *testing.T, binary, ingress, egress, mode string) {
	t.Helper()
	target, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := target.SetReadBuffer(1024 * 1024); err != nil {
		t.Fatal(err)
	}
	go func() {
		buffer := make([]byte, 65535)
		for {
			n, peer, err := target.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			if _, err = target.WriteToUDP(buffer[:n], peer); err != nil {
				return
			}
		}
	}()
	goID := NewIdentity()
	inPub := goID.PublicKey()
	var inKey string
	if ingress == "rust" {
		inKey, inPub = rustTestKey(t, binary)
	}
	var remote, outPub string
	var goServer *QUICTunnelServer
	if egress == "go" {
		server := testQUICServer(t, 0, nil)
		goServer = server
		if !server.security.Apply(protocol.TunnelPolicy{LeaseUntil: time.Now().Add(time.Minute).Unix(),
			Grants: []protocol.TunnelGrant{{Scope: 7, Peer: inPub, Protocol: "udp", Targets: []string{target.LocalAddr().String()}}}}).Ready {
			t.Fatal("Go UDP grant not ready")
		}
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		remote = net.JoinHostPort("127.0.0.1", strconv.Itoa(server.listener.Addr().(*net.UDPAddr).Port))
		outPub = server.security.Identity.PublicKey()
	} else {
		key, pub := rustTestKey(t, binary)
		outPub = pub
		remote = rustTestRole(t, binary, "egress-udp", "127.0.0.1:0", target.LocalAddr().String(), "7", key, inPub)
	}
	var open func() (net.Conn, error)
	if ingress == "go" {
		client, err := NewClientWithOptions("quic", remote, DefaultPoolSize, ClientOptions{ForceUDPStream: mode == "stream"},
			&ClientSecurity{Identity: goID, Peer: outPub, DefaultScope: 7})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		open = func() (net.Conn, error) {
			return client.OpenPacketStream("127.0.0.1", target.LocalAddr().(*net.UDPAddr).Port)
		}
	} else {
		listen := rustTestRole(t, binary, "ingress-udp", "127.0.0.1:0", remote, target.LocalAddr().String(), "7", inKey, outPub, mode)
		open = func() (net.Conn, error) { return net.Dial("udp4", listen) }
	}
	before := QUICDiagnostics()
	clients := make([]net.Conn, 5)
	for i := range clients {
		conn, err := open()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		clients[i] = conn
	}
	buffer := make([]byte, 65535)
	// Five sessions span four physical connections. Reuse all five local sources
	// while interleaving native traffic with stream fallback and near-maximum UDP.
	for _, size := range []int{64, 1200, 1400, 45000, 64, 65000, 64} {
		expected := make([][]byte, len(clients))
		for i, conn := range clients {
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			payload := bytes.Repeat([]byte{byte(size), byte(i + 1)}, size/2)
			expected[i] = payload
			if n, err := conn.Write(payload); err != nil || n != size {
				t.Fatalf("send %d bytes: %d, %v", size, n, err)
			}
		}
		for i, conn := range clients {
			n, err := conn.Read(buffer)
			if err != nil || !bytes.Equal(buffer[:n], expected[i]) {
				t.Fatalf("source %d echo %d bytes: %d, %v", i, size, n, err)
			}
		}
	}
	if ingress == "go" || egress == "go" {
		after := QUICDiagnostics()
		if mode == "auto" && (after.DatagramSent <= before.DatagramSent || after.DatagramReceived <= before.DatagramReceived ||
			after.FallbackSent <= before.FallbackSent || after.FallbackReceived <= before.FallbackReceived) {
			t.Fatalf("expected native and fallback traffic in both directions: before %+v, after %+v", before, after)
		}
		if mode == "stream" && (after.DatagramSent != before.DatagramSent || after.DatagramReceived != before.DatagramReceived) {
			t.Fatalf("forced stream sent native datagrams")
		}
	}
	if ingress == "rust" && goServer != nil && mode == "auto" {
		testUDPAcrossReconnect(t, goServer, clients[0])
	}
}

func testUDPAcrossReconnect(t *testing.T, server *QUICTunnelServer, client net.Conn) {
	t.Helper()
	server.mu.Lock()
	connections := make([]*quic.Conn, 0, len(server.connections))
	for connection := range server.connections {
		connections = append(connections, connection)
	}
	server.mu.Unlock()
	if len(connections) != DefaultPoolSize {
		t.Fatalf("before reconnect: saw %d physical sessions", len(connections))
	}
	for _, connection := range connections {
		_ = connection.CloseWithError(0, "reconnect test")
	}
	deadline := time.Now().Add(5 * time.Second)
	for attempt := byte(0); time.Now().Before(deadline); attempt++ {
		payload := []byte{0xfa, 0xce, attempt}
		_ = client.SetDeadline(time.Now().Add(250 * time.Millisecond))
		if _, err := client.Write(payload); err != nil {
			t.Fatal(err)
		}
		var buffer [32]byte
		n, err := client.Read(buffer[:])
		if err == nil && bytes.Equal(buffer[:n], payload) {
			return
		}
	}
	t.Fatal("UDP source did not recover after all physical sessions closed")
}
