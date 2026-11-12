package resource

import (
	"net"
	"sync"
	"testing"
)

func TestInboundBoundsAcceptanceAndRealOwnerReturn(t *testing.T) {
	b := NewInboundBudget(2, 2, 1)
	x, _ := b.BeginTransport()
	y, _ := b.BeginTransport()
	if _, e := b.BeginTransport(); e != ErrInboundTransport {
		t.Fatal(e)
	}
	a, _ := x.BeginAuthorize()
	if _, e := x.BeginAuthorize(); e != ErrConnectionAuth {
		t.Fatal(e)
	}
	c, _ := y.BeginAuthorize()
	if _, e := x.BeginAuthorize(); e != ErrInboundAuth {
		t.Fatal(e)
	}
	a.Accept()
	a.Accept()
	if b.Stats().Authorizing != 1 || !a.Accepted() {
		t.Fatal("accept did not end establishing phase")
	}
	next, e := x.BeginAuthorize()
	if e != nil {
		t.Fatal(e)
	}
	next.Release()
	worker := a.RetainTransport()
	x.Release()
	x.Release()
	a.Release()
	a.Release()
	if b.Stats().Transports != 2 {
		t.Fatal("real retained work lost transport owner")
	}
	if _, e := x.BeginAuthorize(); e != net.ErrClosed {
		t.Fatal("closed owner admitted auth", e)
	}
	worker.Release()
	c.Release()
	y.Release()
	s := b.Stats()
	if s.Transports != 0 || s.Authorizing != 0 || s.TransportDenied != 1 || s.AuthDenied != 1 || s.ConnectionDenied != 1 {
		t.Fatal(s)
	}
}
func TestInboundConcurrentCyclesRemainBounded(t *testing.T) {
	b := NewInboundBudget(4, 3, 2)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 200; n++ {
				c, e := b.BeginTransport()
				if e != nil {
					continue
				}
				a, e := c.BeginAuthorize()
				if e == nil {
					child := a.RetainTransport()
					a.Accept()
					c.Release()
					a.Release()
					child.Release()
				} else {
					c.Release()
				}
			}
		}()
	}
	wg.Wait()
	s := b.Stats()
	if s.Transports != 0 || s.Authorizing != 0 || s.PeakTransports > 4 || s.PeakAuthorizing > 3 {
		t.Fatal(s)
	}
}
func TestInboundConfigurationFreezesAndValidates(t *testing.T) {
	s := inboundSource{budget: NewInboundBudget(2, 2, 1)}
	if s.configure(0, 1) == nil || s.configure(1, 0) == nil {
		t.Fatal("invalid config")
	}
	if e := s.configure(3, 4); e != nil {
		t.Fatal(e)
	}
	b := s.get()
	if s.configure(5, 5) == nil || s.get() != b {
		t.Fatal("source replaced after first use")
	}
	for raw, valid := range map[string]bool{"1024": true, "1": true, "0": false, "-1": false, "bad": false, "": false, "9223372036854775808": false} {
		_, e := ParseInboundLimit(raw, "inbound")
		if (e == nil) != valid {
			t.Fatal(raw, e)
		}
	}
}
