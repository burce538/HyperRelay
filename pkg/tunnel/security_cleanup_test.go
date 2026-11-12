package tunnel

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
)

type slowSecurityClose struct {
	net.Conn
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (c *slowSecurityClose) Close() error {
	c.once.Do(func() { close(c.entered); <-c.release })
	return c.Conn.Close()
}

func TestSecuritySlowRevocationIsBoundedAndDoesNotBlockPolicyApply(t *testing.T) {
	s := NewServerSecurity(NewIdentity())
	alice := NewIdentity()
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); s.Close() }()
	p := testPolicy(alice, 7)
	s.Apply(p)
	var raw []*slowSecurityClose
	var owned []net.Conn
	for i := 0; i < 18; i++ {
		left, right := net.Pipe()
		defer right.Close()
		c := &slowSecurityClose{Conn: left, entered: make(chan struct{}), release: release}
		raw = append(raw, c)
		conn, e := s.Dial(authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}, func(string, string) (net.Conn, error) { return c, nil })
		if e != nil {
			t.Fatal(e)
		}
		owned = append(owned, conn)
	}
	p.Grants = nil
	start := time.Now()
	s.Apply(p)
	if time.Since(start) > time.Second {
		t.Fatal("policy apply waited for physical Close")
	}
	deadline := time.Now().Add(time.Second)
	for s.cleanup.Pending() != 16 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.ReclaimPending() != 18 || s.cleanup.Pending() != 16 || s.Status().ActiveTargets != 18 {
		t.Fatal("revoked resources were forgotten", s.Status(), s.ReclaimPending(), s.cleanup.Pending())
	}
	entered := 0
	for _, r := range raw {
		select {
		case <-r.entered:
			entered++
		default:
		}
	}
	if entered > 8 {
		t.Fatal("unbounded cleanup workers", entered)
	}
	for _, c := range owned {
		if _, e := c.Write([]byte("revoked")); e != ErrTunnelAuthorization {
			t.Fatal("revoked connection allowed new writes", e)
		}
	}
	s.Apply(testPolicy(alice, 7))
	var dials atomic.Int32
	if c, e := s.Dial(authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}, func(string, string) (net.Conn, error) { dials.Add(1); return nil, net.ErrClosed }); c != nil || e != ErrTunnelAuthorization || dials.Load() != 0 {
		t.Fatal("cleanup pressure admitted more targets")
	}
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("Close reported resources reclaimed while blocked")
	default:
	}
	unblock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not drain after release")
	}
	if s.ReclaimPending() != 0 || s.Status().ActiveTargets != 0 {
		t.Fatal("cleanup leaked resources")
	}
}

func TestSecurityLateDialAfterRevocationRemainsOwnedUntilClosed(t *testing.T) {
	s := NewServerSecurity(NewIdentity())
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); s.Close() }()
	left, right := net.Pipe()
	defer right.Close()
	c := &slowSecurityClose{Conn: left, entered: make(chan struct{}), release: release}
	_, e := s.Dial(authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}, func(string, string) (net.Conn, error) {
		p := testPolicy(alice, 7)
		p.Grants = []protocol.TunnelGrant{}
		s.Apply(p)
		return c, nil
	})
	if e != ErrTunnelAuthorization {
		t.Fatal(e)
	}
	select {
	case <-c.entered:
	case <-time.After(time.Second):
		t.Fatal("late target was not scheduled for reclamation")
	}
	if s.Status().ActiveTargets != 1 || s.ReclaimPending() != 1 {
		t.Fatal("late unauthorized dial was untracked")
	}
	unblock()
}

func TestSecurityShutdownJoinsLateDialAndItsActualClose(t *testing.T) {
	s := NewServerSecurity(NewIdentity())
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	dialEntered, dialRelease, closeRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var dialOnce, closeOnce sync.Once
	unblockDial := func() { dialOnce.Do(func() { close(dialRelease) }) }
	unblockClose := func() { closeOnce.Do(func() { close(closeRelease) }) }
	defer func() { unblockDial(); unblockClose(); s.Close() }()
	left, right := net.Pipe()
	defer right.Close()
	c := &slowSecurityClose{Conn: left, entered: make(chan struct{}), release: closeRelease}
	dialDone := make(chan error, 1)
	go func() {
		_, e := s.Dial(authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}, func(string, string) (net.Conn, error) { close(dialEntered); <-dialRelease; return c, nil })
		dialDone <- e
	}()
	<-dialEntered
	stopped := make(chan struct{})
	go func() { s.Close(); close(stopped) }()
	deadline := time.Now().Add(time.Second)
	for s.ReclaimPending() != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.ReclaimPending() != 1 {
		t.Fatal("in-flight dial was not retained by shutdown")
	}
	select {
	case <-stopped:
		t.Fatal("security stopped before its in-flight dial returned")
	default:
	}
	unblockDial()
	select {
	case e := <-dialDone:
		if e != ErrTunnelAuthorization {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("late dial did not return rejection")
	}
	select {
	case <-c.entered:
	case <-time.After(time.Second):
		t.Fatal("late connection had no cleanup owner")
	}
	select {
	case <-stopped:
		t.Fatal("late connection Close was not joined")
	default:
	}
	unblockClose()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not finish after actual release")
	}
	if s.ReclaimPending() != 0 || s.Status().ActiveTargets != 0 {
		t.Fatal("late dial leaked a target")
	}
}
