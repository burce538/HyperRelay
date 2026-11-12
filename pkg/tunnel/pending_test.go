package tunnel

import (
	"net"
	"sync"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/resource"
)

func pendingBoundary(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("security pending boundary timed out")
	}
}
func TestRF03AuthorizedPendingRejectsBeforeDialAndRollsBackTCP(t *testing.T) {
	tcp := resource.NewTCPWorkBudget(4)
	s := NewServerSecurity(NewIdentity(), tcp)
	defer s.Close()
	s.pendingBudget = resource.NewPendingBudget(1, 1, 1)
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	req := authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}
	if _, e := s.Dial(authorizedRequest{}, func(string, string) (net.Conn, error) { t.Fatal("unauthorized dial"); return nil, nil }); e == nil || s.pendingBudget.Stats().Used != 0 {
		t.Fatal("unauthorized request reserved work", e)
	}
	hold, e := s.pendingBudget.Begin(8)
	if e != nil {
		t.Fatal(e)
	}
	defer hold.End()
	if _, e := s.Dial(req, func(string, string) (net.Conn, error) { t.Fatal("overloaded dial"); return nil, nil }); !resource.IsPendingRejected(e) || tcp.Used() != 0 || len(s.pending) != 0 {
		t.Fatal("pending denial leaked TCP or security work", e)
	}
	hold.End()
	c, e := s.Dial(req, func(string, string) (net.Conn, error) { return &budgetFastConn{}, nil })
	if e != nil {
		t.Fatal(e)
	}
	if s.pendingBudget.Stats().Used != 0 || tcp.Used() != 1 {
		t.Fatal("accepted work still pending")
	}
	c.Close()
	if tcp.Used() != 0 {
		t.Fatal("TCP slot leaked")
	}
}

type pendingSecurityConn struct {
	budgetFastConn
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (c *pendingSecurityConn) Close() error {
	c.once.Do(func() { close(c.entered); <-c.release })
	return nil
}
func TestRF03AuthorizedPendingPeerSharedAcrossTCPUDPAndRevocation(t *testing.T) {
	tcp := resource.NewTCPWorkBudget(4)
	s := NewServerSecurity(NewIdentity(), tcp)
	s.pendingBudget = resource.NewPendingBudget(3, 1, 2)
	alice, bob := NewIdentity(), NewIdentity()
	policy := testPolicy(alice, 7, 8)
	other := testPolicy(bob, 9)
	policy.Grants = append(policy.Grants, other.Grants...)
	s.Apply(policy)
	entered, release, closing, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var d, c sync.Once
	unblockDial := func() { d.Do(func() { close(release) }) }
	unblockClose := func() { c.Do(func() { close(closed) }) }
	defer func() { unblockDial(); unblockClose(); s.Close() }()
	raw := &pendingSecurityConn{entered: closing, release: closed}
	done := make(chan struct{})
	req := authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}
	go func() {
		defer close(done)
		conn, e := s.Dial(req, func(string, string) (net.Conn, error) { close(entered); <-release; return raw, nil })
		if conn != nil || e == nil {
			t.Error("revoked late target was accepted")
		}
	}()
	pendingBoundary(t, entered)
	udp := req
	udp.scope = 8
	udp.mode = 1
	if _, e := s.Dial(udp, func(string, string) (net.Conn, error) {
		t.Fatal("same authenticated peer bypassed pending cap")
		return nil, nil
	}); !resource.IsPendingRejected(e) {
		t.Fatal(e)
	}
	bobreq := udp
	bobreq.peer = bob.PublicKey()
	bobreq.scope = 9
	if _, e := s.Dial(bobreq, func(string, string) (net.Conn, error) { return nil, net.ErrClosed }); e != net.ErrClosed {
		t.Fatal("independent peer blocked", e)
	}
	s.Apply(protocol.TunnelPolicy{LeaseUntil: time.Now().Add(time.Minute).Unix()})
	unblockDial()
	pendingBoundary(t, closing)
	stats := s.pendingBudget.Stats()
	if stats.Used != 1 || stats.PeerEntries != 1 || tcp.Used() != 1 {
		t.Fatal("revoked late Close refunded early", stats, tcp.Used())
	}
	unblockClose()
	pendingBoundary(t, done)
	s.Close()
	stats = s.pendingBudget.Stats()
	if stats.Used != 0 || stats.RuleEntries != 0 || stats.PeerEntries != 0 || tcp.Used() != 0 {
		t.Fatal("security pending leaked", stats, tcp.Used())
	}
}
