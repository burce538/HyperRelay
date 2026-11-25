//go:build rustinterop

package tunnel

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/relay"
)

// TestRustQUICBenchRole runs one isolated Go role in the Linux benchmark fixture.
// Its static grant and process boundary match the Rust prototype.
func TestRustQUICBenchRole(t *testing.T) {
	role := os.Getenv("NYANPASS_BENCH_ROLE")
	udpMode := os.Getenv("NYANPASS_BENCH_UDP_MODE")
	if role == "" {
		t.Skip("benchmark fixture")
	}
	if udpMode != "" {
		diagnostics.Enabled.Store(true)
		go observeBenchUDP(t.Context())
	}
	id := NewIdentity()
	// Public keys are exchanged by the orchestrator before either role starts.
	fmt.Println("public", id.PublicKey())
	var peer, target, bind, remote string
	if _, err := fmt.Fscan(os.Stdin, &peer, &target, &bind, &remote); err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	switch role {
	case "egress":
		bindPort, err := strconv.Atoi(bind)
		if err != nil {
			t.Fatal(err)
		}
		server := testQUICServer(t, bindPort, nil)
		security := NewServerSecurity(id)
		t.Cleanup(security.Close)
		if err := server.SetSecurity(security); err != nil {
			t.Fatal(err)
		}
		network := "tcp"
		if udpMode != "" {
			network = "udp"
		}
		policy := protocol.TunnelPolicy{LeaseUntil: time.Now().Add(110 * time.Second).Unix(),
			Grants: []protocol.TunnelGrant{{Scope: 7, Peer: peer, Protocol: network, Targets: []string{target}}}}
		if !security.Apply(policy).Ready {
			t.Fatal("test grant not ready")
		}
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		go observeBenchConnections(t.Context(), server)
		fmt.Println("ready", server.listener.Addr())
		<-t.Context().Done()
	case "ingress":
		client, err := NewClientWithOptions("quic", remote, DefaultPoolSize,
			ClientOptions{ForceUDPStream: udpMode == "stream"}, &ClientSecurity{Identity: id, Peer: peer, DefaultScope: 7})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		pool := client.(*MultiSessionPool)
		<-pool.warmDone
		warm, cancel := context.WithTimeout(t.Context(), EstablishmentTimeout)
		defer cancel()
		for i := 0; i < DefaultPoolSize; i++ {
			session, err := pool.getSession(warm, i)
			if err != nil {
				t.Fatal(err)
			}
			conn := session.(*QuicSessionWrapper).conn
			context.AfterFunc(conn.Context(), func() {
				fmt.Printf("connection closed: %v\n", context.Cause(conn.Context()))
			})
		}
		if udpMode != "" {
			_, portText, err := net.SplitHostPort(bind)
			if err != nil {
				t.Fatal(err)
			}
			listenPort, err := strconv.Atoi(portText)
			if err != nil {
				t.Fatal(err)
			}
			udp, err := forwarder.NewUDPForwarderWithDialer(7, listenPort, target, func(ctx context.Context, _, _ string) (net.Conn, error) {
				return client.OpenPacketStreamContext(ctx, host, port)
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := udp.Start(nil); err != nil {
				t.Fatal(err)
			}
			defer udp.Close()
			fmt.Println("ready", bind)
			<-t.Context().Done()
			return
		}
		listener, err := net.Listen("tcp4", bind)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		fmt.Println("ready", listener.Addr())
		var active atomic.Int32
		for {
			socket, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			if active.Add(1) > 400 {
				active.Add(-1)
				socket.Close()
				continue
			}
			go func() {
				defer active.Add(-1)
				defer socket.Close()
				stream, err := client.OpenStream(host, port)
				if err == nil {
					defer stream.Close()
					relay.Streams(socket, stream)
				}
			}()
		}
	default:
		t.Fatalf("unknown benchmark role %q", role)
	}
}

func observeBenchUDP(ctx context.Context) {
	ticks := time.NewTicker(time.Second)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			stats := QUICDiagnostics()
			fmt.Printf("udp-stats native=%d fallback=%d receive_drops=%d stream_channels=%d\n",
				stats.DatagramSent, stats.FallbackSent, stats.ReceiveDrops, stats.StreamOnlyChannels)
		}
	}
}

func observeBenchConnections(ctx context.Context, server *QUICTunnelServer) {
	active := make(map[*quic.Conn]struct{})
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			server.mu.Lock()
			for conn := range server.connections {
				if _, exists := active[conn]; exists {
					continue
				}
				active[conn] = struct{}{}
				context.AfterFunc(conn.Context(), func() {
					fmt.Printf("connection closed: %v\n", context.Cause(conn.Context()))
				})
			}
			for conn := range active {
				if _, exists := server.connections[conn]; !exists {
					delete(active, conn)
				}
			}
			server.mu.Unlock()
		}
	}
}
