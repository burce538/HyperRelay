package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"hyperrelay/pkg/protocol"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func securityServer(t *testing.T, kind string, security *ServerSecurity, dials *atomic.Int32) string {
	t.Helper()
	dial := func(string, string) (net.Conn, error) {
		dials.Add(1)
		left, right := net.Pipe()
		go func() { defer right.Close(); io.Copy(right, right) }()
		return left, nil
	}
	if kind == "quic" {
		server := NewQUICTunnelServer(0, dial)
		if e := server.SetSecurity(security); e != nil {
			t.Fatal(e)
		}
		if e := server.Start(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { server.Close() })
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(server.listener.Addr().(*net.UDPAddr).Port))
	}
	server := NewTLSTunnelServer(0, dial)
	if e := server.SetSecurity(security); e != nil {
		t.Fatal(e)
	}
	if e := server.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { server.Close() })
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(server.listener.Addr().(*net.TCPAddr).Port))
}
func testPolicy(identity *Identity, scopes ...uint) protocol.TunnelPolicy {
	p := protocol.TunnelPolicy{LeaseUntil: time.Now().Add(time.Minute).Unix()}
	for _, scope := range scopes {
		p.Grants = append(p.Grants, protocol.TunnelGrant{Peer: identity.PublicKey(), Scope: scope, Protocol: "all", Targets: []string{"127.0.0.1:53533"}})
	}
	return p
}
func secureClient(t *testing.T, kind, address string, identity *Identity, peer string) Client {
	t.Helper()
	client, e := NewClient(kind, address, 1, &ClientSecurity{Identity: identity, Peer: peer, AllowPlaintext: true})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { client.Close() })
	return client
}
func securityOpen(client Client, scope uint, udp bool, port int) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(WithScope(context.Background(), scope), time.Second)
	defer cancel()
	if udp {
		return client.OpenPacketStreamContext(ctx, "127.0.0.1", port)
	}
	return client.OpenStreamContext(ctx, "127.0.0.1", port)
}
func securityEcho(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetDeadline(time.Now().Add(time.Second))
	if _, e := c.Write([]byte("proof")); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, 5)
	if _, e := io.ReadFull(c, b); e != nil || string(b) != "proof" {
		t.Fatal(string(b), e)
	}
	c.SetDeadline(time.Time{})
}
func TestSecurityFourProtocolsBindPeerRuleNetworkAndTarget(t *testing.T) {
	for _, kind := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(kind, func(t *testing.T) {
			identity := NewIdentity()
			security := NewServerSecurity(NewIdentity())
			defer security.Close()
			security.AllowPlaintext = true
			security.Apply(testPolicy(identity, 7))
			var dials atomic.Int32
			addr := securityServer(t, kind, security, &dials)
			client := secureClient(t, kind, addr, identity, security.Identity.PublicKey())
			for _, udp := range []bool{false, true} {
				c, e := securityOpen(client, 7, udp, 53533)
				if e != nil {
					t.Fatal(e)
				}
				securityEcho(t, c)
				c.Close()
			}
			accepted := dials.Load()
			for _, item := range []struct {
				scope uint
				port  int
			}{{8, 53533}, {7, 53534}} {
				c, e := securityOpen(client, item.scope, false, item.port)
				if c != nil {
					c.Close()
				}
				if e == nil {
					t.Fatal("unauthorized rule/target accepted")
				}
			}
			stranger := secureClient(t, kind, addr, NewIdentity(), security.Identity.PublicKey())
			c, e := securityOpen(stranger, 7, false, 53533)
			if c != nil {
				c.Close()
			}
			if e == nil || dials.Load() != accepted {
				t.Fatal("unauthorized peer reached target", e, dials.Load(), accepted)
			}
			policy := testPolicy(identity, 7)
			policy.Grants[0].Protocol = "tcp"
			security.Apply(policy)
			c, e = securityOpen(client, 7, true, 53533)
			if c != nil {
				c.Close()
			}
			if e == nil {
				t.Fatal("TCP grant authorized UDP")
			}
		})
	}
}
func TestSecurityWrongExitKeyRejectsEveryProtocol(t *testing.T) {
	for _, kind := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(kind, func(t *testing.T) {
			identity := NewIdentity()
			security := NewServerSecurity(NewIdentity())
			defer security.Close()
			security.AllowPlaintext = true
			security.Apply(testPolicy(identity, 7))
			var dials atomic.Int32
			address := securityServer(t, kind, security, &dials)
			client := secureClient(t, kind, address, identity, NewIdentity().PublicKey())
			c, e := securityOpen(client, 7, false, 53533)
			if c != nil {
				c.Close()
			}
			if e == nil || dials.Load() != 0 {
				t.Fatal("wrong exit identity accepted", e, dials.Load())
			}
		})
	}
}
func TestSecurityRevocationRotationAndSharedPool(t *testing.T) {
	alice, bob := NewIdentity(), NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	security.AllowPlaintext = true
	security.Apply(testPolicy(alice, 7, 8))
	var dials atomic.Int32
	address := securityServer(t, "http", security, &dials)
	manager := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	trust := &ClientSecurity{Identity: alice, Peer: security.Identity.PublicKey(), AllowPlaintext: true}
	first, release, e := manager.AcquireSecureClient("http", address, 2, trust, "boot")
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	same, release2, e := manager.AcquireSecureClient("http", address, 2, trust, "boot")
	if e != nil || same != first {
		t.Fatal("rules lost shared physical pool", e)
	}
	defer release2()
	denied := *trust
	denied.AllowPlaintext = false
	if _, r, e := manager.AcquireSecureClient("http", address, 2, &denied, "boot"); e == nil {
		r()
		t.Fatal("cache reuse bypassed plaintext opt-in")
	}
	denied = *trust
	denied.DefaultScope = 7
	if _, r, e := manager.AcquireSecureClient("http", address, 2, &denied, "boot"); e == nil {
		r()
		t.Fatal("shared pool carried an implicit rule scope")
	}
	c7, e := securityOpen(first, 7, false, 53533)
	if e != nil {
		t.Fatal(e)
	}
	defer c7.Close()
	c8, e := securityOpen(first, 8, false, 53533)
	if e != nil {
		t.Fatal(e)
	}
	defer c8.Close()
	securityEcho(t, c7)
	securityEcho(t, c8)
	security.Disconnected()
	securityEcho(t, c8)
	if c, e := securityOpen(first, 8, false, 53533); e == nil {
		c.Close()
		t.Fatal("disconnected control accepted new business")
	}
	security.Apply(testPolicy(alice, 8))
	c7.SetReadDeadline(time.Now().Add(time.Second))
	if _, e = c7.Read(make([]byte, 1)); e == nil || securityTimeout(e) {
		t.Fatal("revoked connection survived")
	}
	securityEcho(t, c8)
	security.Apply(testPolicy(bob, 8))
	if c, e := securityOpen(first, 8, false, 53533); e == nil {
		c.Close()
		t.Fatal("rotated old identity survived")
	}
	next := secureClient(t, "http", address, bob, security.Identity.PublicKey())
	c, e := securityOpen(next, 8, false, 53533)
	if e != nil {
		t.Fatal(e)
	}
	securityEcho(t, c)
	c.Close()
	expired := testPolicy(bob, 8)
	expired.Grants[0].ExpiresAt = time.Now().Add(-time.Second).Unix()
	security.Apply(expired)
	if c, e := securityOpen(next, 8, false, 53533); e == nil {
		c.Close()
		t.Fatal("expired grant accepted")
	}
}

type recordingSecurityConn struct {
	net.Conn
	writes [][]byte
}

func (c *recordingSecurityConn) Write(data []byte) (int, error) {
	c.writes = append(c.writes, append([]byte(nil), data...))
	return c.Conn.Write(data)
}
func TestSecurityChallengeRejectsReplayAndTampering(t *testing.T) {
	identity := NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	trust := &ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey(), DefaultScope: 7}
	left, right := net.Pipe()
	recorded := &recordingSecurityConn{Conn: left}
	result := make(chan error, 1)
	go func() { _, e := serverAuthorize(right, security); right.Close(); result <- e }()
	if e := clientAuthorize(context.Background(), recorded, trust, 0, 0, "127.0.0.1", 53533); e != nil {
		t.Fatal(e)
	}
	left.Close()
	if e := <-result; e != nil {
		t.Fatal(e)
	}
	for _, tamper := range []bool{false, true} {
		left, right = net.Pipe()
		left.SetDeadline(time.Now().Add(time.Second))
		go func() { _, e := serverAuthorize(right, security); right.Close(); result <- e }()
		writeFull(left, recorded.writes[0])
		reply := make([]byte, 96)
		if _, e := io.ReadFull(left, reply); e != nil {
			t.Fatal(e)
		}
		body := append([]byte(nil), recorded.writes[1]...)
		if tamper {
			body[14] ^= 1
		}
		writeFull(left, body)
		left.Close()
		if e := <-result; !errors.Is(e, ErrTunnelAuthorization) {
			t.Fatal("replay or tampering accepted", e)
		}
	}
}
func TestSecurityPlaintextDefaultsAndLegacyCannotDial(t *testing.T) {
	identity := NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	security.Apply(testPolicy(identity, 7))
	var dials atomic.Int32
	address := securityServer(t, "http", security, &dials)
	if c, e := NewClient("http", address, 1, &ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey()}); e == nil {
		c.Close()
		t.Fatal("plaintext implicitly enabled")
	}
	security.AllowPlaintext = true // No stream has yet been accepted.
	legacy, e := NewClient("http", address, 1)
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	if c, e := securityOpen(legacy, 7, false, 53533); e == nil {
		c.Close()
		t.Fatal("legacy unauthenticated header accepted")
	}
	if dials.Load() != 0 {
		t.Fatal("legacy header dialed target")
	}
	if _, e := CanonicalTarget("http://host:443"); e == nil {
		t.Fatal("URI target accepted")
	}
	if bytes.Equal(identity.public, security.Identity.public) {
		t.Fatal("test identities collided")
	}
}

func TestSecurityPendingRenewalAndLeaseExpiry(t *testing.T) {
	identity := NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	security.AllowPlaintext = true
	policy := testPolicy(identity, 7)
	security.Apply(policy)
	var dials atomic.Int32
	address := securityServer(t, "http", security, &dials)
	client := secureClient(t, "http", address, identity, security.Identity.PublicKey())
	conn, e := securityOpen(client, 7, false, 53533)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	securityEcho(t, conn)
	security.Apply(protocol.TunnelPolicy{Pending: true})
	if security.Status().Ready {
		t.Fatal("pending policy accepted new business")
	}
	securityEcho(t, conn)
	security.Apply(policy)
	securityEcho(t, conn)
	policy.LeaseUntil = time.Now().Add(2 * time.Second).Unix()
	security.Apply(policy)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, e = conn.Read(make([]byte, 1)); e == nil || securityTimeout(e) {
		t.Fatal("expired lease left established target open")
	}
	if security.Status().Ready {
		t.Fatal("expired lease remained ready")
	}
	security.Close()
	security.Apply(testPolicy(identity, 7))
	if security.Status().Ready {
		t.Fatal("closed security authority resurrected")
	}
}

func securityTimeout(e error) bool { var n net.Error; return errors.As(e, &n) && n.Timeout() }

func TestSecurityUnknownPeerRecoveryDoesNotBlockConfirmedPeer(t *testing.T) {
	alice, bob := NewIdentity(), NewIdentity()
	security := NewServerSecurity(NewIdentity())
	defer security.Close()
	security.AllowPlaintext = true
	initial := testPolicy(alice, 7)
	initial.Grants = append(initial.Grants, testPolicy(bob, 8).Grants[0])
	security.Apply(initial)
	var dials atomic.Int32
	address := securityServer(t, "http", security, &dials)
	a := secureClient(t, "http", address, alice, security.Identity.PublicKey())
	b := secureClient(t, "http", address, bob, security.Identity.PublicKey())
	old, e := securityOpen(b, 8, false, 53533)
	if e != nil {
		t.Fatal(e)
	}
	defer old.Close()
	securityEcho(t, old)
	security.mu.Lock()
	originalLease := security.grants[grantKey(bob.PublicKey(), 8)].leaseUntil
	security.mu.Unlock()
	partial := testPolicy(alice, 7)
	pending := testPolicy(bob, 8).Grants[0]
	pending.Peer = ""
	partial.PendingGrants = []protocol.TunnelGrant{pending}
	partial.LeaseUntil = time.Now().Add(90 * time.Second).Unix()
	security.Apply(partial)
	fresh, e := securityOpen(a, 7, false, 53533)
	if e != nil {
		t.Fatal("confirmed peer was blocked by unrelated recovery", e)
	}
	securityEcho(t, fresh)
	fresh.Close()
	securityEcho(t, old)
	if fresh, e := securityOpen(b, 8, false, 53533); e == nil {
		fresh.Close()
		t.Fatal("unknown peer created new business")
	}
	security.mu.Lock()
	retainedLease := security.grants[grantKey(bob.PublicKey(), 8)].leaseUntil
	security.mu.Unlock()
	if retainedLease != originalLease || !security.Status().Ready || security.Status().PendingGrants != 1 {
		t.Fatal("unknown grant renewed or whole server blocked", originalLease, retainedLease, security.Status())
	}
}
