package resource

import (
	"sync"
	"testing"
)

func TestOutboundSlotsBoundedRetainedAndReclaimed(t *testing.T) {
	b := NewOutboundBudget(4, 2)
	a, e := b.Reserve("a", 2)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.Reserve("a", 1); e != ErrPeerOutboundSlots {
		t.Fatal(e)
	}
	c, _ := b.Reserve("b", 2)
	if _, e = b.Reserve("c", 1); e != ErrOutboundSlots {
		t.Fatal(e)
	}
	child := a.Fork()
	a.Release()
	if b.Stats().Reserved != 4 {
		t.Fatal("retained pool work returned slots early")
	}
	child.Release()
	c.Release()
	a.Release()
	if s := b.Stats(); s.Reserved != 0 || s.PeerEntries != 0 {
		t.Fatal(s)
	}
	for _, n := range []int{0, 17, 1 << 30} {
		if _, e = b.Reserve("p", n); e != ErrOutboundPoolSize {
			t.Fatal(e)
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				l, e := b.Reserve("shared", 1)
				if e == nil {
					l.Release()
				}
			}
		}()
	}
	wg.Wait()
	if s := b.Stats(); s.Reserved != 0 || s.PeerEntries != 0 || s.Peak > 4 {
		t.Fatal(s)
	}
	for i := 0; i < 1000; i++ {
		l, e := b.Reserve(EndpointPendingPeer("endpoint", stringPort(i)), 1)
		if e != nil {
			t.Fatal(e)
		}
		l.Release()
	}
	if b.Stats().PeerEntries != 0 {
		t.Fatal("historical endpoint retained")
	}
}
func TestOutboundStartupConfiguration(t *testing.T) {
	s := outboundSource{budget: NewOutboundBudget(1, 1)}
	if s.configure(0, 1) == nil || s.configure(1, 0) == nil {
		t.Fatal("invalid config")
	}
	if e := s.configure(4, 2); e != nil {
		t.Fatal(e)
	}
	old := s.get()
	if s.configure(8, 4) == nil || s.get() != old {
		t.Fatal("live budget replaced")
	}
	for raw, valid := range map[string]bool{"1024": true, "1": true, "0": false, "-1": false, "": false, "x": false, "9223372036854775808": false} {
		_, e := ParseOutboundLimit(raw, "outbound-slot-limit")
		if (e == nil) != valid {
			t.Fatal(raw, e)
		}
	}
}
