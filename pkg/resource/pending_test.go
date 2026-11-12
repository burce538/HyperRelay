package resource

import (
	"context"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"
)

type pendingConn struct {
	net.Conn
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (c *pendingConn) Close() error {
	c.once.Do(func() {
		if c.entered != nil {
			close(c.entered)
		}
		if c.release != nil {
			<-c.release
		}
	})
	return nil
}
func pendingWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("pending boundary timed out")
	}
}
func pendingZero(t *testing.T, b *PendingBudget) {
	t.Helper()
	s := b.Stats()
	if s.Used != 0 || s.RuleEntries != 0 || s.PeerEntries != 0 {
		t.Fatal("pending index or slot leaked", s)
	}
}

func TestPendingProcessRulePeerBoundsAndReturn(t *testing.T) {
	b := NewPendingBudget(3, 1, 2)
	a, _ := b.Begin(1)
	defer a.End()
	if _, e := a.Attempt("peer", func() (net.Conn, error) { return &pendingConn{}, nil }); e != nil {
		t.Fatal(e)
	}
	c, _ := b.Begin(1)
	if _, e := b.Begin(1); e != errRulePending {
		t.Fatal("rule cap", e)
	}
	if _, e := c.Attempt("peer", func() (net.Conn, error) { t.Fatal("peer rejection dialed"); return nil, nil }); e != errPeerPending {
		t.Fatal("peer cap", e)
	}
	d, _ := b.Begin(2)
	if _, e := b.Begin(3); e != errProcessPending {
		t.Fatal("process cap", e)
	}
	a.End()
	a.End()
	if _, e := c.Attempt("peer", func() (net.Conn, error) { return nil, net.ErrClosed }); e != net.ErrClosed {
		t.Fatal(e)
	}
	// A failed attempt releases only its peer and permits the next target.
	if _, e := c.Attempt("other", func() (net.Conn, error) { return &pendingConn{}, nil }); e != nil {
		t.Fatal(e)
	}
	c.End()
	d.End()
	pendingZero(t, b)
	s := b.Stats()
	if s.ProcessDenied != 1 || s.RuleDenied != 1 || s.PeerDenied != 1 || s.Peak != 3 {
		t.Fatal(s)
	}
}
func TestPendingEarlyEndRetainsDialAndLateClose(t *testing.T) {
	b := NewPendingBudget(1, 1, 1)
	p, _ := b.Begin(1)
	entered, release, closing, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once1, once2 sync.Once
	unblockDial := func() { once1.Do(func() { close(release) }) }
	unblockClose := func() { once2.Do(func() { close(closed) }) }
	defer unblockClose()
	defer unblockDial()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, e := p.Attempt("peer", func() (net.Conn, error) {
			close(entered)
			<-release
			return &pendingConn{entered: closing, release: closed}, nil
		})
		if conn != nil || e != net.ErrClosed {
			t.Error("ended operation accepted late connection", e)
		}
	}()
	pendingWait(t, entered)
	p.End()
	p.End()
	if s := b.Stats(); s.Used != 1 || s.PeerEntries != 1 {
		t.Fatal("returned before dial", s)
	}
	unblockDial()
	pendingWait(t, closing)
	if _, e := b.Begin(2); e != errProcessPending {
		t.Fatal("returned before actual Close", e)
	}
	unblockClose()
	pendingWait(t, done)
	pendingZero(t, b)
}
func TestPendingCanceledContextDisposesLateSuccess(t *testing.T) {
	b := NewPendingBudget(1, 1, 1)
	p, _ := b.Begin(1)
	defer p.End()
	ctx, cancel := context.WithCancel(context.Background())
	ctx = WithPending(ctx, p, "")
	closed := make(chan struct{})
	conn, e := PendingDial(ctx, "host:1", func() (net.Conn, error) { cancel(); return &pendingConn{entered: closed}, nil })
	if conn != nil || e != context.Canceled {
		t.Fatal(conn, e)
	}
	pendingWait(t, closed)
	p.End()
	pendingZero(t, b)
}
func TestPendingConcurrentBoundAndUniqueKeyReclamation(t *testing.T) {
	b := NewPendingBudget(4, 2, 2)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			for n := 0; n < 200; n++ {
				p, e := b.Begin(id*1000 + uint(n))
				if e != nil {
					continue
				}
				c, e := p.Attempt("shared", func() (net.Conn, error) { return &pendingConn{}, nil })
				if c != nil {
					c.Close()
				}
				if e != nil && !IsPendingRejected(e) {
					t.Error(e)
				}
				p.End()
			}
		}(uint(i))
	}
	wg.Wait()
	pendingZero(t, b)
	if b.Stats().Peak > 4 {
		t.Fatal("process cap exceeded")
	}
	for i := 0; i < 1000; i++ {
		p, e := b.Begin(uint(i))
		if e != nil {
			t.Fatal(e)
		}
		c, e := p.Attempt(EndpointPendingPeer("target", net.JoinHostPort("example", stringPort(i))), func() (net.Conn, error) { return &pendingConn{}, nil })
		if e != nil {
			t.Fatal(e)
		}
		c.Close()
		p.End()
	}
	pendingZero(t, b)
}
func stringPort(i int) string { return strconv.Itoa(i + 1) }
func TestPendingConfigurationAndCanonicalPeer(t *testing.T) {
	s := pendingSource{budget: NewPendingBudget(10, 5, 2)}
	if s.configure(0, 1) == nil || s.configure(1, -1) == nil {
		t.Fatal("invalid config")
	}
	if e := s.configure(2, 1); e != nil {
		t.Fatal(e)
	}
	b := s.get()
	if s.configure(3, 2) == nil || s.get() != b {
		t.Fatal("live source replaced")
	}
	for raw, valid := range map[string]bool{"1024": true, "1": true, "0": false, "-1": false, "bad": false, "9223372036854775808": false} {
		_, e := ParsePendingLimit(raw, "pending")
		if (e == nil) != valid {
			t.Fatal(raw, e)
		}
	}
	if EndpointPendingPeer("target", "EXAMPLE.com:080") != EndpointPendingPeer("target", "example.com:80") {
		t.Fatal("DNS case/port aliases")
	}
	if EndpointPendingPeer("target", "[0:0:0:0:0:0:0:1]:80") != EndpointPendingPeer("target", "[::1]:80") {
		t.Fatal("IP aliases")
	}
}
