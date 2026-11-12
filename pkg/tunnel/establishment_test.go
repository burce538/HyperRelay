package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/xtaci/smux"
)

func testTunnelServer(t *testing.T, protocol string, dial func(string, string) (net.Conn, error)) int {
	t.Helper()
	if protocol == "quic" {
		s := testQUICServer(t, 0, dial)
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s.listener.Addr().(*net.UDPAddr).Port
	}
	s := testTLSServer(t, 0, dial)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s.listener.Addr().(*net.TCPAddr).Port
}

func TestProtocolACKCancellation(t *testing.T) {
	for _, protocol := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(protocol, func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			port := testTunnelServer(t, protocol, func(string, string) (net.Conn, error) { <-release; return nil, errors.New("test target unavailable") })
			client, err := testNewClient(t, protocol, fmt.Sprintf("127.0.0.1:%d", port), 1)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			for _, udp := range []bool{false, true} {
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				start := time.Now()
				var conn net.Conn
				if udp {
					conn, err = client.OpenPacketStreamContext(ctx, "localhost", 1234)
				} else {
					conn, err = client.OpenStreamContext(ctx, "localhost", 1234)
				}
				cancel()
				if err == nil {
					conn.Close()
					t.Fatal("missing ACK accepted")
				}
				if time.Since(start) > time.Second {
					t.Fatalf("ACK cancellation exceeded budget: %v", time.Since(start))
				}
			}
		})
	}
}

func TestProtocolsSurviveEstablishmentTimeout(t *testing.T) {
	target, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		b := make([]byte, 64)
		for {
			n, a, err := target.ReadFromUDP(b)
			if err != nil {
				return
			}
			target.WriteToUDP(b[:n], a)
		}
	}()
	connections := map[string]net.Conn{}
	for _, protocol := range []string{"tls_simple", "http", "ws", "quic"} {
		port := testTunnelServer(t, protocol, nil)
		client, err := testNewClient(t, protocol, fmt.Sprintf("127.0.0.1:%d", port), 1)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := client.OpenPacketStreamContext(ctx, "127.0.0.1", target.LocalAddr().(*net.UDPAddr).Port)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		connections[protocol] = conn
	}
	time.Sleep(EstablishmentTimeout + 100*time.Millisecond)
	for protocol, conn := range connections {
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, err := conn.Write([]byte("ok")); err != nil {
			t.Fatalf("%s write after establishment: %v", protocol, err)
		}
		var b [8]byte
		if n, err := conn.Read(b[:]); err != nil || string(b[:n]) != "ok" {
			t.Fatalf("%s read after establishment: %v", protocol, err)
		}
	}
}

func TestPoolCallerDeadlineIncludesSlotWait(t *testing.T) {
	started := make(chan struct{})
	p := NewMultiSessionPool("test", "unused", 1, func(ctx context.Context, _ string, _ int) (Session, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	defer p.Close()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := p.OpenStreamContext(ctx, "localhost", 1234)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("slot wait ignored deadline: %v, %v", err, time.Since(start))
	}
}

func TestPoolACKDeadlineDoesNotCloseHealthySession(t *testing.T) {
	left, right := net.Pipe()
	server, _ := smux.Server(right, nil)
	client, _ := smux.Client(left, nil)
	defer server.Close()
	p := NewMultiSessionPool("test", "unused", 1, func(context.Context, string, int) (Session, error) {
		return &SmuxSessionWrapper{Session: client}, nil
	})
	defer p.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		stream, err := server.AcceptStream()
		if err != nil {
			return
		}
		defer stream.Close()
		_, _ = io.Copy(io.Discard, stream) // Read the header, deliberately send no ACK.
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	if conn, err := p.OpenStreamContext(ctx, "localhost", 1234); err == nil {
		conn.Close()
		t.Fatal("silent ACK accepted")
	}
	if time.Since(start) > 500*time.Millisecond || client.IsClosed() {
		t.Fatal("ACK timeout blocked or destroyed shared session")
	}
	server.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("server did not exit")
	}
}

func TestEstablishmentCancellationClearedAfterSuccess(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	go func() { _, _ = right.Write([]byte{0}); _, _ = io.Copy(right, right) }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	if err := establishConn(ctx, left, func() error { var b [1]byte; _, err := left.Read(b[:]); return err }); err != nil {
		t.Fatal(err)
	}
	cancel()
	time.Sleep(50 * time.Millisecond)
	left.SetDeadline(time.Now().Add(time.Second))
	if _, err := left.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := left.Read(b[:]); err != nil || b[0] != 'x' {
		t.Fatalf("established connection poisoned: %v", err)
	}
}

func TestQUICDatagramDeadlineCanExpireResetAndWakeRead(t *testing.T) {
	target, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer target.Close()
	server := testQUICServer(t, 0, nil)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := testNewClient(t, "quic", server.listener.Addr().String(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := client.OpenPacketStream("127.0.0.1", target.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	dg := diagnosticUnderlying(conn).(*QuicDatagramConn)
	done := make(chan error, 1)
	go func() { var b [8]byte; _, err := conn.Read(b[:]); done <- err }()
	conn.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked reader not awakened")
	}
	conn.SetReadDeadline(time.Time{})
	dg.deliverPacket([]byte("ok"))
	var b [8]byte
	if n, err := conn.Read(b[:]); err != nil || string(b[:n]) != "ok" {
		t.Fatalf("deadline reset failed: %v", err)
	}
	conn.SetWriteDeadline(time.Now().Add(-time.Second))
	if _, err := conn.Write([]byte("x")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("fast datagram path ignored deadline: %v", err)
	}
	conn.SetWriteDeadline(time.Time{})
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
}
