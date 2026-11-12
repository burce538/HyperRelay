package tunnel

import (
	"context"
	"errors"
	"net"
	"hyperrelay/pkg/resource"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRF03OutboundSlotsShareEndpointsAcrossProtocolsAndEpochs(t *testing.T) {
	b := resource.NewOutboundBudget(4, 2)
	opts := ClientOptions{DisablePrewarm: true, slotBudget: b}
	a, e := NewClientWithOptions("http", "EXIT:080", 2, opts)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	if _, e = NewClientWithOptions("quic", "exit:80", 1, opts); !errors.Is(e, resource.ErrPeerOutboundSlots) {
		t.Fatal("protocol bypassed endpoint cap", e)
	}
	other, e := NewClientWithOptions("http", "different:80", 2, opts)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if _, e = NewClientWithOptions("http", "third:80", 1, opts); e != resource.ErrOutboundSlots {
		t.Fatal("process cap", e)
	}
	a.Close()
	other.Close()
	if s := b.Stats(); s.Reserved != 0 || s.PeerEntries != 0 {
		t.Fatal(s)
	}
	m := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	identity, peer := NewIdentity(), NewIdentity()
	trust := &ClientSecurity{Identity: identity, Peer: peer.PublicKey()}
	c, release, e := m.AcquireSecureClient("quic", "same:80", 2, trust, "epoch-a", opts)
	if e != nil {
		t.Fatal(e)
	}
	again, r2, e := m.AcquireSecureClient("quic", "same:80", 2, trust, "epoch-a", opts)
	if e != nil || again != c || b.Stats().Reserved != 2 {
		t.Fatal("shared reference double charged", e)
	}
	if _, _, e = m.AcquireSecureClient("quic", "same:80", 1, trust, "epoch-b", opts); e != resource.ErrPeerOutboundSlots {
		t.Fatal("epoch bypass", e)
	}
	release()
	if b.Stats().Reserved != 2 {
		t.Fatal("first reference released pool")
	}
	r2()
	if b.Stats().Reserved != 0 || len(m.clients) != 0 {
		t.Fatal("last reference leaked")
	}
}

type outboundCloseSession struct {
	closed  atomic.Bool
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (s *outboundCloseSession) OpenStream() (net.Conn, error) { return nil, net.ErrClosed }
func (s *outboundCloseSession) IsClosed() bool                { return s.closed.Load() }
func (s *outboundCloseSession) Close() error {
	s.once.Do(func() { close(s.entered); <-s.release; s.closed.Store(true) })
	return nil
}
func TestRF03OutboundSlotsHoldLateDialAndFailedClose(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "late-success", true: "failed-with-session"}[failed], func(t *testing.T) {
			b := resource.NewOutboundBudget(1, 1)
			entered, dialRelease, closeRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var d, c sync.Once
			unblockDial := func() { d.Do(func() { close(dialRelease) }) }
			unblockClose := func() { c.Do(func() { close(closeRelease) }) }
			raw := &outboundCloseSession{entered: make(chan struct{}), release: closeRelease}
			p, e := newBoundedMultiSessionPool("test", "endpoint:1", 1, func(context.Context, string, int) (Session, error) {
				close(entered)
				<-dialRelease
				if failed {
					return raw, net.ErrClosed
				}
				return raw, nil
			}, ClientOptions{slotBudget: b})
			if e != nil {
				t.Fatal(e)
			}
			defer func() { unblockDial(); unblockClose(); p.Close() }()
			pendingBoundary(t, entered)
			done := make(chan struct{})
			go func() { p.Close(); close(done) }()
			unblockDial()
			pendingBoundary(t, raw.entered)
			if _, e = b.Reserve("other", 1); e != resource.ErrOutboundSlots {
				t.Fatal("pending actual Close returned reservation", e)
			}
			unblockClose()
			pendingBoundary(t, done)
			if s := b.Stats(); s.Reserved != 0 || s.PeerEntries != 0 {
				t.Fatal(s)
			}
		})
	}
}

type outboundOpenSession struct {
	entered chan struct{}
	release <-chan struct{}
}

func (s *outboundOpenSession) OpenStream() (net.Conn, error) {
	close(s.entered)
	<-s.release
	return nil, net.ErrClosed
}
func (*outboundOpenSession) IsClosed() bool { return false }
func (*outboundOpenSession) Close() error   { return nil }
func TestRF03OutboundSlotsHoldUncooperativeStreamOpen(t *testing.T) {
	b := resource.NewOutboundBudget(1, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	raw := &outboundOpenSession{entered: make(chan struct{}), release: release}
	p, e := newBoundedMultiSessionPool("test", "endpoint:1", 1, func(context.Context, string, int) (Session, error) { return raw, nil }, ClientOptions{DisablePrewarm: true, slotBudget: b})
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	done := make(chan struct{})
	go func() { p.OpenStream("127.0.0.1", 1); close(done) }()
	pendingBoundary(t, raw.entered)
	p.Close()
	if b.Stats().Reserved != 1 {
		t.Fatal("unfinished OpenStream lost slot ownership")
	}
	unblock()
	pendingBoundary(t, done)
	if b.Stats().Reserved != 0 {
		t.Fatal("open work leaked")
	}
}
func TestRF03OutboundSlotsRejectBeforePoolArraysAndReclaimCycles(t *testing.T) {
	if _, e := NewClientWithOptions("http", "unused:1", 1<<30, ClientOptions{DisablePrewarm: true}); e != resource.ErrOutboundPoolSize {
		t.Fatal("unbounded pool size admitted", e)
	}
	b := resource.NewOutboundBudget(4, 4)
	for i := 0; i < 100; i++ {
		p, e := NewClientWithOptions("quic", "endpoint:1", 4, ClientOptions{DisablePrewarm: true, slotBudget: b})
		if e != nil {
			t.Fatal(e)
		}
		p.Close()
		if s := b.Stats(); s.Reserved != 0 || s.PeerEntries != 0 {
			t.Fatal("cycle leaked", i, s)
		}
	}
	denied := NewMultiSessionPool("test", "unused:1", 1<<30, func(context.Context, string, int) (Session, error) {
		t.Fatal("denied constructor dialed")
		return nil, nil
	})
	defer denied.Close()
	if _, e := denied.OpenStream("127.0.0.1", 1); e != resource.ErrOutboundPoolSize {
		t.Fatal("compatibility constructor was not inert", e)
	}
}
