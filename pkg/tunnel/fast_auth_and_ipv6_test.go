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

	"github.com/quic-go/quic-go"
	"github.com/xtaci/smux"
)

func TestFastAuthSingleWriteAndMTLSGuard(t *testing.T) {
	identity := NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	trust := &ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey(), DefaultScope: 7}

	// 1. Valid mTLS peer accepts single-write v3 header with zero challenge RTT.
	left, right := net.Pipe()
	recorded := &recordingSecurityConn{Conn: left}
	gotCh := make(chan authorizedRequest, 1)
	errCh := make(chan error, 1)
	go func() {
		req, err := serverAuthorizeWithPeer(right, security, identity.PublicKey())
		right.Close()
		gotCh <- req
		errCh <- err
	}()
	if err := clientAuthorizeFast(context.Background(), recorded, trust, 2, 42, "127.0.0.1", 53533); err != nil {
		t.Fatal(err)
	}
	left.Close()
	if err := <-errCh; err != nil {
		t.Fatalf("fast auth failed: %v", err)
	}
	req := <-gotCh
	if len(recorded.writes) != 1 {
		t.Fatalf("expected 1 single write (0 extra RTT), got %d writes", len(recorded.writes))
	}
	if req.peer != identity.PublicKey() || req.scope != 7 || req.mode != 2 || req.channel != 42 || req.host != "127.0.0.1" || req.port != 53533 {
		t.Fatalf("unexpected authorizedRequest: %+v", req)
	}

	// 2. Sending v3 fast header without a verified mTLS peer MUST be rejected.
	left, right = net.Pipe()
	go func() {
		_, err := serverAuthorizeWithPeer(right, security, "")
		right.Close()
		errCh <- err
	}()
	// Server rejects immediately after reading the 3-byte magic, so the unbuffered
	// pipe write may receive io.ErrClosedPipe for the remaining bytes.
	_ = writeFull(left, recorded.writes[0])
	left.Close()
	if err := <-errCh; !errors.Is(err, ErrTunnelAuthorization) {
		t.Fatalf("expected ErrTunnelAuthorization for v3 without mTLS peer, got: %v", err)
	}
}

func TestFastAuthNegotiationAndLegacyCompatibility(t *testing.T) {
	for _, proto := range []string{"tls_simple", "quic"} {
		t.Run(proto+"_fast_and_legacy", func(t *testing.T) {
			identity := NewIdentity()
			security := NewServerSecurity(NewIdentity())
			defer security.Close()
			security.Apply(testPolicy(identity, 7))
			var dials atomic.Int32
			addr := securityServer(t, proto, security, &dials)

			// New client <-> new server negotiates fastAuth automatically.
			client, err := NewClientWithOptions(proto, addr, 1, ClientOptions{DisablePrewarm: true, TLSSmuxV2: true},
				&ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey()})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			for _, udp := range []bool{false, true} {
				c, err := securityOpen(client, 7, udp, 53533)
				if err != nil {
					t.Fatalf("open udp=%v failed: %v", udp, err)
				}
				securityEcho(t, c)
				_ = c.Close()
			}
			pool := client.(*MultiSessionPool)
			sess := pool.sessions[0]
			fastCap, ok := sess.(interface{ SupportsFastAuth() bool })
			if !ok || !fastCap.SupportsFastAuth() {
				t.Fatalf("%s session did not negotiate fast auth", proto)
			}

			// Verify an anonymous peer requesting fastauth ALPN WITHOUT a client cert
			// cannot inject a v3 header.
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if proto == "tls_simple" {
				rawTLS, err := tls.Dial("tcp", addr, &tls.Config{
					InsecureSkipVerify: true,
					MinVersion:         tls.VersionTLS13,
					NextProtos:         []string{tlsFastAuthALPN},
				})
				if err != nil {
					t.Fatal(err)
				}
				defer rawTLS.Close()
				smuxSess, err := smux.Client(rawTLS, defaultSmuxConfig(ctx))
				if err != nil {
					t.Fatal(err)
				}
				defer smuxSess.Close()
				st, err := smuxSess.OpenStreamContext(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				_ = st.SetDeadline(time.Now().Add(time.Second))
				trust := &ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey(), DefaultScope: 7}
				_ = clientAuthorizeFast(ctx, st, trust, 0, 0, "127.0.0.1", 53533)
				var ack [1]byte
				if _, err := io.ReadFull(st, ack[:]); err == nil && ack[0] == 0 {
					t.Fatal("anonymous TLS client spoofed v3 fast auth")
				}
			} else {
				qConn, err := quic.DialAddr(ctx, addr, &tls.Config{
					InsecureSkipVerify: true,
					MinVersion:         tls.VersionTLS13,
					NextProtos:         []string{QuicFastAuthALPN},
				}, &quic.Config{EnableDatagrams: true})
				if err != nil {
					t.Fatal(err)
				}
				defer qConn.CloseWithError(0, "done")
				st, err := qConn.OpenStreamSync(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				_ = st.SetDeadline(time.Now().Add(time.Second))
				trust := &ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey(), DefaultScope: 7}
				_ = clientAuthorizeFast(ctx, NewQuicStreamConn(st, qConn.LocalAddr(), qConn.RemoteAddr()), trust, 0, 0, "127.0.0.1", 53533)
				var ack [1]byte
				if _, err := io.ReadFull(st, ack[:]); err == nil && ack[0] == 0 {
					t.Fatal("anonymous QUIC client spoofed v3 fast auth")
				}
			}
		})
	}
}

func TestFastAuthNewClientFallsBackToLegacyServer(t *testing.T) {
	// Simulate an older v1.0.6 TLS server that only advertises legacy ALPNs (no fastauth).
	identity := NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	security.Apply(testPolicy(identity, 7))

	srv := NewTLSTunnelServer(0, func(_, _ string) (net.Conn, error) {
		left, right := net.Pipe()
		go func() { defer right.Close(); _, _ = io.Copy(right, right) }()
		return left, nil
	})
	defer srv.Close()
	if err := srv.SetSecurity(security); err != nil {
		t.Fatal(err)
	}
	// Restrict server ALPN to legacy v1.0.6 set only.
	srv.tlsConfig.NextProtos = []string{tlsSmuxV2ALPN, tlsTunnelALPN}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.listener.Addr().(*net.TCPAddr).Port))
	client, err := NewClientWithOptions("tls_simple", addr, 1, ClientOptions{DisablePrewarm: true, TLSSmuxV2: true},
		&ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	conn, err := securityOpen(client, 7, false, 53533)
	if err != nil {
		t.Fatalf("new client failed against legacy ALPN server: %v", err)
	}
	securityEcho(t, conn)
	_ = conn.Close()

	sess := client.(*MultiSessionPool).sessions[0].(*SmuxSessionWrapper)
	if sess.version != 2 {
		t.Fatalf("expected SMUX v2 fallback, got v%d", sess.version)
	}
	if sess.SupportsFastAuth() {
		t.Fatal("expected fastAuth=false against legacy server")
	}
}

func TestQUICServerDualStackIPv4AndIPv6(t *testing.T) {
	identity := NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	security.Apply(testPolicy(identity, 7))

	srv := NewQUICTunnelServer(0, func(_, _ string) (net.Conn, error) {
		left, right := net.Pipe()
		go func() { defer right.Close(); _, _ = io.Copy(right, right) }()
		return left, nil
	})
	defer srv.Close()
	if err := srv.SetSecurity(security); err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(srv.Addr().(*net.UDPAddr).Port)

	// 1. IPv4 loopback must always work.
	c4 := secureClient(t, "quic", net.JoinHostPort("127.0.0.1", port), identity, security.Identity.PublicKey())
	for _, udp := range []bool{false, true} {
		s, err := securityOpen(c4, 7, udp, 53533)
		if err != nil {
			t.Fatalf("QUIC IPv4 open udp=%v failed: %v", udp, err)
		}
		securityEcho(t, s)
		_ = s.Close()
	}

	// 2. IPv6 loopback works whenever the host supports ::1 UDP.
	probe, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Skipf("IPv6 loopback unavailable on this host: %v", err)
	}
	_ = probe.Close()

	c6 := secureClient(t, "quic", net.JoinHostPort("::1", port), identity, security.Identity.PublicKey())
	for _, udp := range []bool{false, true} {
		s, err := securityOpen(c6, 7, udp, 53533)
		if err != nil {
			t.Fatalf("QUIC IPv6 open udp=%v failed: %v", udp, err)
		}
		securityEcho(t, s)
		_ = s.Close()
	}
}
