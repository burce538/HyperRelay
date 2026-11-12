package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"hyperrelay/pkg/resource"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type rf05Stream struct {
	reads   atomic.Int32
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (c *rf05Stream) Read(b []byte) (int, error) {
	if c.reads.Add(1) == 1 {
		b[0] = 0
		return 1, nil
	}
	if c.entered != nil {
		c.once.Do(func() { close(c.entered) })
	}
	if c.release != nil {
		<-c.release
	}
	return 0, io.EOF
}
func (c *rf05Stream) Write(b []byte) (int, error)      { return len(b), nil }
func (c *rf05Stream) Close() error                     { return nil }
func (c *rf05Stream) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *rf05Stream) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *rf05Stream) SetDeadline(time.Time) error      { return nil }
func (c *rf05Stream) SetReadDeadline(time.Time) error  { return nil }
func (c *rf05Stream) SetWriteDeadline(time.Time) error { return nil }

type rf05Session struct {
	closed   atomic.Bool
	makeConn func() net.Conn
}

func (s *rf05Session) OpenStream() (net.Conn, error) { return s.makeConn(), nil }
func (s *rf05Session) IsClosed() bool                { return s.closed.Load() }
func (s *rf05Session) Close() error                  { s.closed.Store(true); return nil }

func TestRF05LogicalCapacitySharesSlotsAndRetainsActualIO(t *testing.T) {
	b := resource.NewOutboundBudget(2, 2)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var made atomic.Int32
	p, err := newBoundedMultiSessionPool("test", "endpoint:1", 2, func(context.Context, string, int) (Session, error) {
		return &rf05Session{makeConn: func() net.Conn {
			if made.Add(1) == 1 {
				return &rf05Stream{entered: entered, release: release}
			}
			return &rf05Stream{}
		}}, nil
	}, ClientOptions{DisablePrewarm: true, logicalLimit: 1, slotBudget: b})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { unblock(); p.Close() }()
	a, err := p.OpenStream("target", 1)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.OpenStream("target", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = p.OpenStream("target", 1); !resource.IsAdmissionRejected(err) {
		t.Fatal("capacity bypass", err)
	}
	readDone := make(chan struct{})
	go func() { a.Read(make([]byte, 1)); close(readDone) }()
	<-entered
	done := make(chan struct{})
	go func() { p.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("pool released in-flight logical IO")
	case <-time.After(20 * time.Millisecond):
	}
	if b.Stats().Reserved != 2 {
		t.Fatal("physical slot reservation returned early")
	}
	unblock()
	<-readDone
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pool did not finish")
	}
	if b.Stats().Reserved != 0 || p.logicalSlots[0].Load() != 0 || p.logicalSlots[1].Load() != 0 {
		t.Fatal("logical work leaked")
	}
}

func TestRF05SingleSlotDialCoalescingAndFirstRequestRedial(t *testing.T) {
	var dials atomic.Int32
	p, err := newBoundedMultiSessionPool("test", "endpoint:1", 1, func(context.Context, string, int) (Session, error) {
		dials.Add(1)
		return &rf05Session{makeConn: func() net.Conn { return &rf05Stream{} }}, nil
	}, ClientOptions{DisablePrewarm: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, e := p.OpenStream("target", 1)
			if e != nil {
				t.Error(e)
			} else {
				c.Close()
			}
		}()
	}
	wg.Wait()
	if dials.Load() != 1 {
		t.Fatal("one slot dialed concurrently", dials.Load())
	}
	p.sessions[0].Close()
	c, err := p.OpenStream("target", 1)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if dials.Load() != 2 {
		t.Fatal("first request did not rebuild dead preexisting slot")
	}
}

func TestRF05SharedPoolKeyCanonicalIsolation(t *testing.T) {
	id, peer := NewIdentity(), NewIdentity()
	trust := &ClientSecurity{Identity: id, Peer: peer.PublicKey()}
	opts := ClientOptions{DisablePrewarm: true}
	a := sharedClientKey("TLS", "EXIT:080", 2, trust, opts, "epoch")
	if a != sharedClientKey("tls_simple", "exit:80", 2, trust, opts, "epoch") {
		t.Fatal("equivalent endpoint/protocol split")
	}
	other := *trust
	other.AllowPlaintext = true
	if a == sharedClientKey("tls_simple", "exit:80", 2, &other, opts, "epoch") || a == sharedClientKey("tls_simple", "exit:80", 2, trust, opts, "epoch#identity=x") {
		t.Fatal("isolation key collision")
	}
	m := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	c, r, e := m.AcquireSecureClient("tls", "EXIT:080", 1, trust, "epoch", opts)
	if e != nil {
		t.Fatal(e)
	}
	defer r()
	d, s, e := m.AcquireSecureClient("tls_simple", "exit:80", 1, trust, "epoch", opts)
	if e != nil || c != d {
		t.Fatal("shared key not used", e)
	}
	s()
	r()
	if len(m.clients) != 0 || len(m.retiring) != 0 {
		t.Fatal("shared indexes retained")
	}
}

func TestRF05ReplyClassificationIsBackwardCompatible(t *testing.T) {
	for _, code := range []byte{1, 2, 3, 4} {
		var classified *EstablishmentError
		err := readDialReply(code)
		if !errors.As(err, &classified) || !classified.Remote {
			t.Fatal(code, err)
		}
		if code == 3 && !resource.IsAdmissionRejected(err) {
			t.Fatal("remote quota not classified")
		}
		if code != 1 && classified.TargetFailure() {
			t.Fatal("non-target error poisons backend")
		}
	}
	if readDialReply(0) != nil || dialReply(resource.ErrTCPWorkCapacity) != 3 || dialReply(ErrTunnelAuthorization) != 2 || dialReply(net.ErrClosed) != 1 {
		t.Fatal("wire compatibility/classification")
	}
}

func TestRF05RemoteAdmissionStagesFourProtocols(t *testing.T) {
	for _, kind := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(kind, func(t *testing.T) {
			identity := NewIdentity()
			tcp := resource.NewTCPWorkBudget(1)
			security := NewServerSecurity(NewIdentity(), tcp)
			defer security.Close()
			security.udpBudget = resource.NewAuthorizedUDPBudget(1)
			security.AllowPlaintext = true
			security.Apply(testPolicy(identity, 7))
			var dials atomic.Int32
			addr := securityServer(t, kind, security, &dials)
			client := secureClient(t, kind, addr, identity, security.Identity.PublicKey())
			if !tcp.TryAcquire() || !security.udpBudget.TryAcquire() {
				t.Fatal("fixture admission")
			}
			for _, udp := range []bool{false, true} {
				c, e := securityOpen(client, 7, udp, 53533)
				if c != nil {
					c.Close()
				}
				var stage *EstablishmentError
				if !errors.As(e, &stage) || stage.Stage != StageResource || !stage.Remote {
					t.Fatal("remote quota stage", udp, e)
				}
			}
			if dials.Load() != 0 {
				t.Fatal("quota bypass reached target")
			}
			tcp.Release()
			security.udpBudget.Release()
			c, e := securityOpen(client, 8, false, 53533)
			if c != nil {
				c.Close()
			}
			var stage *EstablishmentError
			if !errors.As(e, &stage) || stage.Stage != StageAuthorization {
				t.Fatal("remote auth stage", e)
			}
			c, e = securityOpen(client, 7, false, 53533)
			if e != nil {
				t.Fatal("pool poisoned by rejection", e)
			}
			securityEcho(t, c)
			c.Close()
		})
	}
}
