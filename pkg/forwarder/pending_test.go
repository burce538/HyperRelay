package forwarder

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/resource"
)

func pendingEventually(t *testing.T, check func() bool) {
	t.Helper()
	end := time.Now().Add(time.Second)
	for !check() {
		if time.Now().After(end) {
			t.Fatal("pending condition timed out")
		}
		time.Sleep(time.Millisecond)
	}
}
func TestRF03PendingSharedTCPUDPRejectsBeforeSession(t *testing.T) {
	b := resource.NewPendingBudget(2, 2, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := leaseRelease(release)
	f := NewTCPForwarderWithDialer(11, 0, "held:1", func(context.Context, string, string) (net.Conn, error) {
		close(entered)
		<-release
		return nil, net.ErrClosed
	})
	f.pendingBudget = b
	if e := f.Start(nil); e != nil {
		t.Fatal(e)
	}
	defer func() { unblock(); f.Close() }()
	c, e := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.listener.Addr().(*net.TCPAddr).Port)))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	leaseWait(t, entered)
	var calls atomic.Int32
	u, _ := NewUDPForwarderWithDialer(11, 0, "other:1", func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed })
	u.pendingBudget = b
	defer u.Close()
	u.forwardPacket([]byte("denied"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}, nil)
	s := u.Stats()
	if s.Pending != 0 || s.Sessions != 0 || s.QueuedBufferBytes != 0 || u.ownedSessions.Load() != 0 || calls.Load() != 0 || b.Stats().RuleDenied != 1 {
		t.Fatal("shared rule denial created session/work", s, b.Stats())
	}
	// A different rule is subject to the same process guard, before its dial.
	hold, e := b.Begin(12)
	if e != nil {
		t.Fatal(e)
	}
	other, _ := NewUDPForwarderWithDialer(13, 0, "other:1", func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed })
	other.pendingBudget = b
	defer other.Close()
	other.forwardPacket([]byte("denied"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1001}, nil)
	if b.Stats().ProcessDenied != 1 || calls.Load() != 0 || other.Stats().Sessions != 0 {
		t.Fatal("process denial created work")
	}
	hold.End()
	unblock()
	f.Close()
	if b.Stats().Used != 0 || f.processTCP.Used() != 0 {
		t.Fatal("failed TCP retained admission")
	}
}
func TestRF03PendingLateUDPDisposalRetainsAllLayers(t *testing.T) {
	b := resource.NewPendingBudget(2, 1, 1)
	entered, release, closeRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock, unblockClose := leaseRelease(release), leaseRelease(closeRelease)
	raw := &leaseTestConn{closeStarted: make(chan struct{}), closeRelease: closeRelease}
	f, _ := NewUDPForwarderWithDialer(1, 0, "owned:1", func(context.Context, string, string) (net.Conn, error) { close(entered); <-release; return raw, nil })
	f.pendingBudget = b
	defer func() { unblock(); unblockClose(); f.Close() }()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	f.forwardPacket([]byte("pending"), addr, nil)
	leaseWait(t, entered)
	f.retireSession(getClientKey(addr), leaseFirst(f))
	unblock()
	leaseWait(t, raw.closeStarted)
	s := b.Stats()
	if s.Used != 1 || s.PeerEntries != 1 || s.RuleEntries != 1 {
		t.Fatal("late Close returned budget early", s)
	}
	next, _ := b.Begin(2)
	_, e := next.Attempt(resource.EndpointPendingPeer("target", "owned:1"), func() (net.Conn, error) { t.Fatal("occupied peer dialed"); return nil, nil })
	next.End()
	if !resource.IsPendingRejected(e) {
		t.Fatal(e)
	}
	unblockClose()
	f.Close()
	s = b.Stats()
	if s.Used != 0 || s.PeerEntries != 0 || s.RuleEntries != 0 || f.Stats().QueuedBufferBytes != 0 {
		t.Fatal("late Close leaked", s)
	}
}
func TestRF03PendingEstablishedUDPContinuesAtCapacity(t *testing.T) {
	b := resource.NewPendingBudget(1, 1, 1)
	r, w, cl := make(chan struct{}), make(chan struct{}), make(chan struct{})
	close(cl)
	unread, unwrite := leaseRelease(r), leaseRelease(w)
	raw := &leaseTestConn{readStarted: make(chan struct{}), writeStarted: make(chan struct{}), closeStarted: make(chan struct{}), readRelease: r, writeRelease: w, closeRelease: cl}
	f, _ := NewUDPForwarderWithDialer(1, 0, "active:1", func(context.Context, string, string) (net.Conn, error) { return raw, nil })
	f.pendingBudget = b
	defer func() { unread(); unwrite(); f.Close() }()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	f.forwardPacket([]byte("first"), addr, nil)
	leaseWait(t, raw.readStarted)
	leaseWait(t, raw.writeStarted)
	if b.Stats().Used != 0 {
		t.Fatal("established session consumed pending slot")
	}
	hold, e := b.Begin(2)
	if e != nil {
		t.Fatal(e)
	}
	defer hold.End()
	before := f.Stats().ResourceDrops
	f.forwardPacket([]byte("established"), addr, nil)
	f.forwardPacket([]byte("new"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1001}, nil)
	if f.Stats().ResourceDrops != before+1 || len(leaseFirst(f).sendQueue) != 1 {
		t.Fatal("pending pressure blocked established queue or admitted new source")
	}
	unwrite()
	pendingEventually(t, func() bool { return f.Stats().QueuedBufferBytes == 0 })
	unread()
	f.Close()
}
func TestRF03PendingLBDenialDoesNotPoisonOrFailover(t *testing.T) {
	b := resource.NewPendingBudget(2, 1, 2)
	hold, _ := b.Begin(1)
	defer hold.End()
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if _, e := hold.Attempt("fixed-peer", func() (net.Conn, error) { return left, nil }); e != nil {
		t.Fatal(e)
	}
	op, _ := b.Begin(2)
	defer op.End()
	ctx := resource.WithPending(context.Background(), op, "fixed-peer")
	lb := NewLoadBalancer("failover", []string{"one:1", "two:2"})
	var calls int
	c, _, e := lb.DialUDPWithFailover(ctx, func(context.Context, string, string) (net.Conn, error) { calls++; return nil, net.ErrClosed }, nil)
	if c != nil || !resource.IsPendingRejected(e) || calls != 0 || lb.udpFailedUntil[0] != 0 || lb.udpFailedUntil[1] != 0 || b.Stats().PeerDenied != 1 {
		t.Fatal("local rejection poisoned/failover", e, calls)
	}
}
func TestRF03PendingLBDisposesFailedConnectionBeforeRetry(t *testing.T) {
	b := resource.NewPendingBudget(1, 1, 1)
	op, _ := b.Begin(1)
	defer op.End()
	ctx := resource.WithPending(context.Background(), op, "")
	release := make(chan struct{})
	unblock := leaseRelease(release)
	defer unblock()
	raw := &leaseTestConn{closeStarted: make(chan struct{}), closeRelease: release}
	lb := NewLoadBalancer("failover", []string{"one:1", "two:2"})
	second := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, e := lb.DialUDPWithFailover(ctx, func(_ context.Context, _, addr string) (net.Conn, error) {
			if addr == "one:1" {
				return raw, errors.New("failed with socket")
			}
			close(second)
			return nil, net.ErrClosed
		}, nil)
		if e == nil {
			t.Error("backend failure succeeded")
		}
	}()
	leaseWait(t, raw.closeStarted)
	select {
	case <-second:
		t.Fatal("retry preceded actual cleanup")
	default:
	}
	if b.Stats().PeerEntries != 1 {
		t.Fatal("failed socket lost peer slot")
	}
	unblock()
	leaseWait(t, done)
	leaseWait(t, second)
	op.End()
	if b.Stats().Used != 0 || b.Stats().PeerEntries != 0 {
		t.Fatal("retry leaked")
	}
}
func TestRF03PendingRouteIdentity(t *testing.T) {
	if PendingPeerForRoute("EXIT.example:0443", "", "") != resource.EndpointPendingPeer("tunnel", "exit.example:443") {
		t.Fatal("tunnel alias")
	}
	if PendingPeerForRoute("", "http", "http://alice:secret@PROXY.example") != PendingPeerForRoute("", "http", "http://bob:other@proxy.example:80") {
		t.Fatal("credentials split peer")
	}
	if PendingPeerForRoute("", "direct", "") != "" {
		t.Fatal("direct should select actual target")
	}
	key := PendingPeerForRoute("", "shadowsocks", "ss://opaque-secret")
	if !strings.HasPrefix(key, "proxy-config:") || strings.Contains(key, "secret") {
		t.Fatal("opaque key stores secret")
	}
}
