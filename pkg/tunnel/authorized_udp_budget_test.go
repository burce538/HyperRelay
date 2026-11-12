package tunnel

import (
	"net"
	"hyperrelay/pkg/resource"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRF03AuthorizedUDPSharedAcrossServersAndRetainsIO(t *testing.T) {
	for _, mode := range []byte{1, 2} {
		t.Run(string(rune('0'+mode)), func(t *testing.T) {
			b := resource.NewAuthorizedUDPBudget(1)
			a, s := NewServerSecurity(NewIdentity()), NewServerSecurity(NewIdentity())
			if a.udpBudget != s.udpBudget {
				t.Fatal("default not process-shared")
			}
			a.udpBudget = b
			s.udpBudget = b
			alice := NewIdentity()
			a.Apply(testPolicy(alice, 7))
			s.Apply(testPolicy(alice, 7))
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer func() { unblock(); a.Close(); s.Close() }()
			raw := &budgetIOConn{Conn: &budgetFastConn{}, readEntered: make(chan struct{}), readRelease: release}
			req := authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533, mode: mode}
			c, e := a.Dial(req, func(string, string) (net.Conn, error) { return raw, nil })
			if e != nil {
				t.Fatal(e)
			}
			done := make(chan struct{})
			go func() { c.Read(make([]byte, 1)); close(done) }()
			pendingBoundary(t, raw.readEntered)
			c.Close()
			var calls atomic.Int32
			if _, e = s.Dial(req, func(string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }); e != resource.ErrAuthorizedUDPCapacity || calls.Load() != 0 || b.Used() != 1 {
				t.Fatal("late I/O lost shared UDP work", e, b.Used())
			}
			unblock()
			pendingBoundary(t, done)
			if b.Used() != 0 {
				t.Fatal("last read leaked")
			}
			if _, e = s.Dial(req, func(string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }); e != net.ErrClosed || calls.Load() != 1 || b.Used() != 0 {
				t.Fatal("failed dial did not recover/refund", e)
			}
		})
	}
}
func TestRF03AuthorizedUDPRejectRollbackAndLateClose(t *testing.T) {
	b := resource.NewAuthorizedUDPBudget(1)
	s := NewServerSecurity(NewIdentity())
	s.udpBudget = b
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	defer s.Close()
	if _, e := s.Dial(authorizedRequest{}, func(string, string) (net.Conn, error) { t.Fatal("unauthorized dial"); return nil, nil }); e == nil || b.Used() != 0 {
		t.Fatal("unauthorized work charged")
	}
	req := authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533, mode: 1}
	s.pendingBudget = resource.NewPendingBudget(1, 1, 1)
	hold, _ := s.pendingBudget.Begin(99)
	if _, e := s.Dial(req, func(string, string) (net.Conn, error) { t.Fatal("pending denial dialed"); return nil, nil }); !resource.IsPendingRejected(e) || b.Used() != 0 {
		t.Fatal("pending rollback", e)
	}
	hold.End()
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	raw := &pendingSecurityConn{entered: make(chan struct{}), release: release}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, e := s.Dial(req, func(string, string) (net.Conn, error) { return raw, net.ErrClosed })
		if c != nil || e != net.ErrClosed {
			t.Error("failed socket accepted", e)
		}
	}()
	pendingBoundary(t, raw.entered)
	if b.Used() != 1 {
		t.Fatal("late failed Close released work early")
	}
	unblock()
	pendingBoundary(t, done)
	if b.Used() != 0 {
		t.Fatal("late Close leaked")
	}
}
func TestRF03AuthorizedUDPNoAllocationPerIOAndCycles(t *testing.T) {
	b := resource.NewAuthorizedUDPBudget(1)
	s := NewServerSecurity(NewIdentity())
	s.udpBudget = b
	defer s.Close()
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	req := authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533, mode: 2}
	for i := 0; i < 25; i++ {
		c, e := s.Dial(req, func(string, string) (net.Conn, error) { return &budgetFastConn{}, nil })
		if e != nil {
			t.Fatal(e)
		}
		buf := make([]byte, 64)
		if n := testing.AllocsPerRun(1000, func() { c.Read(buf); c.Write(buf) }); n != 0 {
			t.Fatal("per-I/O lease allocation", n)
		}
		c.Close()
		if b.Used() != 0 {
			t.Fatal("cycle leaked", i)
		}
	}
}
