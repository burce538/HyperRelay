package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"hyperrelay/pkg/resource"
)

func inboundEventually(t *testing.T, check func() bool) {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for !check() {
		if time.Now().After(until) {
			t.Fatal("inbound state did not converge")
		}
		time.Sleep(time.Millisecond)
	}
}
func inboundTLSConfig() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, NextProtos: []string{QuicALPN}}
} // local known fixture certificate only
func TestRF03InboundPhysicalTCPAndQUICShareBudget(t *testing.T) {
	b := resource.NewInboundBudget(1, 4, 2)
	s := NewTLSTunnelServer(0)
	s.inbound = b
	if e := s.Start(); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	held, e := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.listener.Addr().(*net.TCPAddr).Port)))
	if e != nil {
		t.Fatal(e)
	}
	defer held.Close()
	inboundEventually(t, func() bool { return b.Stats().Transports == 1 })
	rejected, e := net.Dial("tcp4", held.RemoteAddr().String())
	if e != nil {
		t.Fatal(e)
	}
	rejected.SetReadDeadline(time.Now().Add(time.Second))
	if _, e = rejected.Read(make([]byte, 1)); e == nil {
		t.Fatal("full physical budget accepted prefix reader")
	}
	rejected.Close()
	q := NewQUICTunnelServer(0, nil)
	q.inbound = b
	if e = q.Start(); e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(q.listener.Addr().(*net.UDPAddr).Port))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	c, e := quic.DialAddr(ctx, addr, inboundTLSConfig(), nil)
	cancel()
	if c != nil {
		c.CloseWithError(0, "")
	}
	if e == nil {
		t.Fatal("QUIC handshake bypassed TCP owner")
	}
	if b.Stats().TransportDenied < 2 {
		t.Fatal("QUIC was not rejected at admission", b.Stats())
	}
	held.Close()
	inboundEventually(t, func() bool { return b.Stats().Transports == 0 })
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	c, e = quic.DialAddr(ctx, addr, inboundTLSConfig(), nil)
	cancel()
	if e != nil {
		t.Fatal("capacity did not recover", e)
	}
	c.CloseWithError(0, "done")
	q.Close()
	inboundEventually(t, func() bool { return b.Stats().Transports == 0 })
	a, _ := net.ResolveUDPAddr("udp4", addr)
	rebind, e := net.ListenUDP("udp4", a)
	if e != nil {
		t.Fatal("owned QUIC UDP socket leaked", e)
	}
	rebind.Close()
}

func inboundFixture(t *testing.T, kind string, b *resource.InboundBudget, dialers ...func(string, string) (net.Conn, error)) (*MultiSessionPool, *ServerSecurity, *atomic.Int32) {
	t.Helper()
	security := NewServerSecurity(NewIdentity())
	security.AllowPlaintext = true
	alice := NewIdentity()
	security.Apply(testPolicy(alice, 7))
	var dials atomic.Int32
	dial := func(network, addr string) (net.Conn, error) {
		dials.Add(1)
		if len(dialers) > 0 {
			return dialers[0](network, addr)
		}
		l, r := net.Pipe()
		go func() { defer r.Close(); io.Copy(r, r) }()
		return l, nil
	}
	var addr string
	if kind == "quic" {
		s := NewQUICTunnelServer(0, dial)
		s.inbound = b
		s.SetSecurity(security)
		if e := s.Start(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(s.listener.Addr().(*net.UDPAddr).Port))
	} else {
		s := NewTLSTunnelServer(0, dial)
		s.inbound = b
		s.SetSecurity(security)
		if e := s.Start(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(s.listener.Addr().(*net.TCPAddr).Port))
	}
	c, e := NewClientWithOptions(kind, addr, 1, ClientOptions{DisablePrewarm: true}, &ClientSecurity{Identity: alice, Peer: security.Identity.PublicKey(), AllowPlaintext: true})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close(); security.Close() })
	return c.(*MultiSessionPool), security, &dials
}
func TestRF03InboundFourProtocolAuthorizationPressureAndRecovery(t *testing.T) {
	for _, kind := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(kind, func(t *testing.T) {
			b := resource.NewInboundBudget(4, 2, 1)
			client, _, dials := inboundFixture(t, kind, b)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			sess, e := client.getSession(ctx, 0)
			if e != nil {
				t.Fatal(e)
			}
			held, e := openSessionStream(ctx, sess)
			if e != nil {
				t.Fatal(e)
			}
			defer held.Close()
			held.Write(securityMagic[:1])
			inboundEventually(t, func() bool { return b.Stats().Authorizing == 1 })
			next, e := openSessionStream(ctx, sess)
			if e != nil {
				t.Fatal(e)
			}
			next.SetDeadline(time.Now().Add(time.Second))
			next.Write(securityMagic[:1])
			_, e = next.Read(make([]byte, 1))
			next.Close()
			if e == nil || dials.Load() != 0 {
				t.Fatal("rejected auth reached target", e, dials.Load())
			}
			if b.Stats().ConnectionDenied == 0 {
				t.Fatal("per-connection auth guard not exercised", b.Stats())
			}
			held.Close()
			inboundEventually(t, func() bool { return b.Stats().Authorizing == 0 })
			active, e := client.OpenStreamContext(WithScope(context.Background(), 7), "127.0.0.1", 53533)
			if e != nil {
				t.Fatal("authorization did not recover", e)
			}
			defer active.Close()
			securityEcho(t, active)
			inboundEventually(t, func() bool { return b.Stats().Authorizing == 0 })
			held2, e := openSessionStream(ctx, sess)
			if e != nil {
				t.Fatal(e)
			}
			held2.Write(securityMagic[:1])
			inboundEventually(t, func() bool { return b.Stats().Authorizing == 1 })
			securityEcho(t, active)
			held2.Close()
			active.Close()
			client.Close()
			inboundEventually(t, func() bool { s := b.Stats(); return s.Authorizing == 0 && s.Transports == 0 })
		})
	}
}

type inboundSlowClose struct {
	net.Conn
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func TestRF03InboundAuthorizationProcessSharedAcrossProtocols(t *testing.T) {
	b := resource.NewInboundBudget(4, 1, 2)
	a, _, _ := inboundFixture(t, "tls_simple", b)
	q, _, dials := inboundFixture(t, "quic", b)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	sess, e := a.getSession(ctx, 0)
	if e != nil {
		t.Fatal(e)
	}
	held, e := openSessionStream(ctx, sess)
	if e != nil {
		t.Fatal(e)
	}
	defer held.Close()
	held.Write(securityMagic[:1])
	inboundEventually(t, func() bool { return b.Stats().Authorizing == 1 })
	c, e := q.OpenStreamContext(WithScope(ctx, 7), "127.0.0.1", 53533)
	if c != nil {
		c.Close()
	}
	if e == nil || dials.Load() != 0 || b.Stats().AuthDenied == 0 {
		t.Fatal("process auth cap did not cover QUIC", e, b.Stats())
	}
	held.Close()
	inboundEventually(t, func() bool { return b.Stats().Authorizing == 0 })
	c, e = q.OpenStreamContext(WithScope(context.Background(), 7), "127.0.0.1", 53533)
	if e != nil {
		t.Fatal(e)
	}
	securityEcho(t, c)
	c.Close()
	a.Close()
	q.Close()
	inboundEventually(t, func() bool { return b.Stats().Transports == 0 })
}

type inboundLateRead struct {
	net.Conn
	reading, closed chan struct{}
	release         <-chan struct{}
	r, c            sync.Once
}

func (c *inboundLateRead) Read([]byte) (int, error) {
	c.r.Do(func() { close(c.reading) })
	<-c.release
	return 0, io.EOF
}
func (c *inboundLateRead) Write(p []byte) (int, error) { return len(p), nil }
func (c *inboundLateRead) Close() error                { c.c.Do(func() { close(c.closed) }); return nil }
func TestRF03InboundUDPWorkersRetainClosedTransport(t *testing.T) {
	for _, mode := range []string{"tls_simple", "quic", "quic_stream"} {
		t.Run(mode, func(t *testing.T) {
			b := resource.NewInboundBudget(1, 2, 1)
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			raw := &inboundLateRead{reading: make(chan struct{}), closed: make(chan struct{}), release: release}
			kind := mode
			if mode == "quic_stream" {
				kind = "quic"
			}
			client, _, _ := inboundFixture(t, kind, b, func(string, string) (net.Conn, error) { return raw, nil })
			client.options.ForceUDPStream = mode == "quic_stream"
			c, e := client.OpenPacketStreamContext(WithScope(context.Background(), 7), "127.0.0.1", 53533)
			if e != nil {
				t.Fatal(e)
			}
			pendingBoundary(t, raw.reading)
			c.Close()
			client.Close()
			pendingBoundary(t, raw.closed)
			if s := b.Stats(); s.Transports != 1 || s.Authorizing != 0 {
				t.Fatal("late target I/O returned owner early", s)
			}
			if _, e = b.BeginTransport(); e != resource.ErrInboundTransport {
				t.Fatal("new transport bypassed unfinished UDP worker", e)
			}
			unblock()
			inboundEventually(t, func() bool { return b.Stats().Transports == 0 })
		})
	}
}

func (*inboundSlowClose) Read([]byte) (int, error)    { return 0, io.EOF }
func (*inboundSlowClose) SetDeadline(time.Time) error { return nil }
func (c *inboundSlowClose) Close() error {
	c.once.Do(func() { close(c.entered); <-c.release })
	return nil
}
func TestRF03InboundPhysicalSlowCloseRetainsSlot(t *testing.T) {
	b := resource.NewInboundBudget(1, 1, 1)
	s := NewTLSTunnelServer(0)
	s.inbound = b
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); s.Close() }()
	c := &inboundSlowClose{entered: make(chan struct{}), release: release}
	done := make(chan struct{})
	go func() { s.handleIncomingConn(c); close(done) }()
	pendingBoundary(t, c.entered)
	if _, e := b.BeginTransport(); e != resource.ErrInboundTransport {
		t.Fatal("Close returned owner early", e)
	}
	unblock()
	pendingBoundary(t, done)
	if b.Stats().Transports != 0 {
		t.Fatal("slow Close leaked")
	}
}

type failingInboundConnID struct{}

func (failingInboundConnID) ConnectionIDLen() int { return 8 }
func (failingInboundConnID) GenerateConnectionID() (quic.ConnectionID, error) {
	return quic.ConnectionID{}, errors.New("controlled connection ID failure")
}
func TestRF03InboundQUICConstructionFailureReleasesContext(t *testing.T) {
	b := resource.NewInboundBudget(1, 1, 1)
	q := NewQUICTunnelServer(0, nil)
	q.inbound = b
	defer q.Close()
	socket, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer socket.Close()
	var entered atomic.Int32
	tr := &quic.Transport{Conn: socket, ConnectionIDGenerator: failingInboundConnID{}, ConnContext: func(ctx context.Context, i *quic.ClientInfo) (context.Context, error) {
		entered.Add(1)
		return q.inboundContext(ctx, i)
	}}
	defer tr.Close()
	cfg, e := q.security.Identity.TLSConfig()
	if e != nil {
		t.Fatal(e)
	}
	cfg.NextProtos = []string{QuicALPN}
	l, e := tr.Listen(cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	c, e := quic.DialAddr(ctx, socket.LocalAddr().String(), inboundTLSConfig(), nil)
	if c != nil {
		c.CloseWithError(0, "")
	}
	if e == nil {
		t.Fatal("forced ID failure succeeded")
	}
	if entered.Load() == 0 {
		t.Fatal("did not reach post-admission construction")
	}
	inboundEventually(t, func() bool { return b.Stats().Transports == 0 })
}
