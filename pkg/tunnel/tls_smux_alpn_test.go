package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtaci/smux"
)

func TestTLSSmuxALPN(t *testing.T) {
	for _, tc := range []struct {
		name        string
		clientV2    bool
		serverV2    bool
		wantVersion int
	}{
		{"default", false, false, 1},
		{"client_only", true, false, 1},
		{"server_only", false, true, 1},
		{"both_opt_in", true, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity := NewIdentity()
			security := NewServerSecurity(NewIdentity())
			t.Cleanup(security.Close)
			security.Apply(testPolicy(identity, 7))
			var targetDials atomic.Int32
			server := NewTLSTunnelServer(0, func(_, _ string) (net.Conn, error) {
				targetDials.Add(1)
				left, right := net.Pipe()
				go func() { defer right.Close(); _, _ = io.Copy(right, right) }()
				return left, nil
			})
			t.Cleanup(func() { _ = server.Close() })
			// Configuring the identity after enabling v2 must retain both ALPNs.
			if tc.serverV2 {
				if err := server.EnableTLSSmuxV2(); err != nil {
					t.Fatal(err)
				}
			}
			if err := server.SetSecurity(security); err != nil {
				t.Fatal(err)
			}
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			if err := server.EnableTLSSmuxV2(); err == nil {
				t.Fatal("changed ALPNs on a running server")
			}
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(server.listener.Addr().(*net.TCPAddr).Port))
			options := ClientOptions{DisablePrewarm: true, TLSSmuxV2: tc.clientV2}
			client, err := NewClientWithOptions("tls_simple", addr, 1, options,
				&ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Close() })

			for _, udp := range []bool{false, true} {
				conn, err := securityOpen(client, 7, udp, 53533)
				if err != nil {
					t.Fatal(err)
				}
				securityEcho(t, conn)
				_ = conn.Close()
			}

			slot := client.(*MultiSessionPool).diagnostics().Slots[0]
			if !slot.Connected || slot.SmuxVersion != tc.wantVersion {
				t.Fatalf("slot negotiated SMUX v%d, want v%d: %+v", slot.SmuxVersion, tc.wantVersion, slot)
			}
			if targetDials.Load() != 2 {
				t.Fatalf("expected two authorized target connections, got %d", targetDials.Load())
			}

			if tc.wantVersion == 2 {
				if conn, err := securityOpen(client, 8, false, 53533); err == nil {
					_ = conn.Close()
					t.Fatal("v2 stream accepted an unauthorized scope")
				}
				wrongPeer := context.WithValue(context.Background(), securityContextKey{},
					&ClientSecurity{Identity: identity, Peer: NewIdentity().PublicKey()})
				if sess, err := dialTLS(wrongPeer, addr, 0, true); !errors.Is(err, ErrTunnelAuthorization) {
					if sess != nil {
						_ = sess.Close()
					}
					t.Fatalf("v2 TLS dial with wrong peer key: %v", err)
				}
				if targetDials.Load() != 2 {
					t.Fatal("unauthorized v2 connection reached the target")
				}
				active, err := securityOpen(client, 7, false, 53533)
				if err != nil {
					t.Fatal(err)
				}
				defer active.Close()
				securityEcho(t, active)
				security.Apply(testPolicy(identity))
				if err := active.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := active.Read(make([]byte, 1)); err == nil || securityTimeout(err) {
					t.Fatalf("revoked v2 stream did not close: %v", err)
				}
			}
		})
	}
}

func TestTLSSmuxALPNWithoutOfferUsesV1(t *testing.T) {
	server := testTLSServer(t, 0, func(_, _ string) (net.Conn, error) {
		left, right := net.Pipe()
		go func() { defer right.Close(); _, _ = io.Copy(right, right) }()
		return left, nil
	})
	if err := server.EnableTLSSmuxV2(); err != nil {
		t.Fatal(err)
	}
	identity := NewIdentity()
	server.security.Apply(testPolicy(identity, 7))
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}

	security := &ClientSecurity{Identity: identity, Peer: server.security.Identity.PublicKey(), DefaultScope: 7}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), securityContextKey{}, security), time.Second)
	defer cancel()
	config := clientTLSConfig(ctx, tlsTunnelALPN)
	config.NextProtos = nil
	dialer := tls.Dialer{Config: config}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(server.listener.Addr().(*net.TCPAddr).Port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := conn.(*tls.Conn).ConnectionState().NegotiatedProtocol; got != "" {
		t.Fatalf("unexpected ALPN %q", got)
	}
	session, err := smux.Client(conn, defaultSmuxConfig(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stream, err := session.OpenStreamContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if err := stream.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := clientAuthorize(ctx, stream, security, 0, 0, "127.0.0.1", 53533); err != nil {
		t.Fatal(err)
	}
	var ack [1]byte
	if _, err := io.ReadFull(stream, ack[:]); err != nil || ack[0] != 0 {
		t.Fatalf("target acknowledgement %v, %v", ack, err)
	}
	securityEcho(t, stream)
}

func TestTLSSmuxPoolKey(t *testing.T) {
	for _, protocol := range []string{"tls_simple", "tls", "smux", "ws", "http", "quic"} {
		old := sharedClientKey(protocol, "127.0.0.1:12345", 1, nil, ClientOptions{})
		optIn := sharedClientKey(protocol, "127.0.0.1:12345", 1, nil, ClientOptions{TLSSmuxV2: true})
		tlsCarrier := protocol == "tls_simple" || protocol == "tls" || protocol == "smux"
		if (old != optIn) != tlsCarrier {
			t.Errorf("unexpected pool sharing for protocol %q", protocol)
		}
	}
}
