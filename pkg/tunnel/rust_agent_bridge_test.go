//go:build rustinterop

package tunnel

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
)

func TestRustQUICAgentBridge(t *testing.T) {
	binary := os.Getenv("NYANPASS_RUST_NODE")
	if binary == "" {
		t.Fatal("set NYANPASS_RUST_NODE to the Linux Rust binary")
	}
	worker, err := StartRustQUIC(binary)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	previous := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(previous)
	for _, mode := range []struct {
		name            string
		ingress, egress *RustQUIC
	}{
		{"rust-go", worker, nil},
		{"go-rust", nil, worker},
		{"rust-rust", worker, worker},
	} {
		t.Run(mode.name, func(t *testing.T) {
			testAgentBridge(t, mode.ingress, mode.egress)
		})
	}
}

func testAgentBridge(t *testing.T, ingress, egress *RustQUIC) {
	t.Helper()
	target, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	udp, err := net.ListenPacket("udp4", target.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buffer := make([]byte, 65535)
		for {
			n, addr, err := udp.ReadFrom(buffer)
			if err != nil {
				return
			}
			_, _ = udp.WriteTo(buffer[:n], addr)
		}
	}()
	body := bytes.Repeat([]byte("agent bridge\n"), 20000)
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
		payload, err := io.ReadAll(conn)
		if err == nil && bytes.Equal(body, payload) {
			_, _ = conn.Write(body)
		}
	}()
	id := NewIdentity()
	server := testQUICServer(t, 0, nil)
	if err := server.SetRustQUIC(egress); err != nil {
		t.Fatal(err)
	}
	if !server.security.Apply(protocol.TunnelPolicy{
		LeaseUntil: time.Now().Add(time.Minute).Unix(),
		Grants:     []protocol.TunnelGrant{{Scope: 7, Peer: id.PublicKey(), Protocol: "all", Targets: []string{target.Addr().String()}}},
	}).Ready {
		t.Fatal("grant not ready")
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	_, remotePort, err := net.SplitHostPort(server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClientWithOptions("quic", net.JoinHostPort("127.0.0.1", remotePort), 1, ClientOptions{RustQUIC: ingress},
		&ClientSecurity{Identity: id, Peer: server.security.Identity.PublicKey(), DefaultScope: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	targetHost, portText, _ := net.SplitHostPort(target.Addr().String())
	port, _ := strconv.Atoi(portText)
	if denied, err := client.OpenStreamContext(WithScope(t.Context(), 8), targetHost, port); !errors.Is(err, ErrTunnelAuthorization) {
		if denied != nil {
			denied.Close()
		}
		t.Fatalf("expected scope denial: %v", err)
	}
	tcp, err := client.OpenStream(targetHost, port)
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	_ = tcp.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = tcp.Write(body); err != nil {
		t.Fatal(err)
	}
	if err = relayCloseWrite(tcp); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(tcp); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("TCP echo %d: %v", len(got), err)
	}
	before := QUICDiagnostics()
	packet, err := client.OpenPacketStream(targetHost, port)
	if err != nil {
		t.Fatal(err)
	}
	defer packet.Close()
	buffer := make([]byte, 65535)
	for _, size := range []int{64, 1400, 45000, 65000, 64} {
		payload := bytes.Repeat([]byte{byte(size)}, size)
		_ = packet.SetDeadline(time.Now().Add(5 * time.Second))
		if n, err := packet.Write(payload); err != nil || n != size {
			t.Fatalf("UDP write %d/%d: %v", n, size, err)
		}
		if n, err := packet.Read(buffer); err != nil || !bytes.Equal(buffer[:n], payload) {
			t.Fatalf("UDP echo %d/%d: %v", n, size, err)
		}
	}
	after := QUICDiagnostics()
	if after.DatagramSent <= before.DatagramSent || after.FallbackSent <= before.FallbackSent {
		t.Fatal("expected native and fallback UDP")
	}
}

func relayCloseWrite(conn net.Conn) error {
	return conn.(interface{ CloseWrite() error }).CloseWrite()
}
