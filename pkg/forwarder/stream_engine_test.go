package forwarder

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/resource"
)

// This listener belongs to the caller, not to StreamEngine.
func streamEnginePair(t *testing.T) (*net.TCPConn, net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.DialTCP("tcp4", nil, l.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	s, err := l.Accept()
	if err != nil {
		c.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); s.Close() })
	return c, s
}

func TestRF04StreamEngineStandaloneHalfCloseAndBilling(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	upload, response := bytes.Repeat([]byte("request"), 20_003), bytes.Repeat([]byte("response"), 18_007)
	targetResult := make(chan bool, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			targetResult <- false
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		got, err := io.ReadAll(c)
		n, werr := c.Write(response)
		targetResult <- err == nil && bytes.Equal(got, upload) && werr == nil && n == len(response)
	}()
	b := resource.NewTCPWorkBudget(1)
	e := NewStreamEngine(StreamEngineConfig{RuleID: 42, TargetAddr: l.Addr().String()})
	e.processTCP = b
	defer e.Close()
	client, accepted := streamEnginePair(t)
	client.SetDeadline(time.Now().Add(3 * time.Second))
	var billed atomic.Uint64
	var wrongRule atomic.Bool
	if !e.Admit(accepted, func(rule uint, n uint64) {
		if rule != 42 {
			wrongRule.Store(true)
		}
		billed.Add(n)
	}) {
		t.Fatal("admission rejected")
	}
	if _, err = client.Write(upload); err != nil {
		t.Fatal(err)
	}
	if err = client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(client)
	if err != nil || !bytes.Equal(got, response) || !<-targetResult {
		t.Fatal("half close/content failed", len(got), err)
	}
	e.Close()
	if wrongRule.Load() || billed.Load() != uint64(len(upload)+len(response)) || b.Used() != 0 || e.ActiveConnections() != 0 || e.pendingBudget.Stats().Used != 0 {
		t.Fatal("accounting or reclamation failed", billed.Load())
	}
}

func TestRF04StreamEngineRejectedCloseIsJoinedBeforeRefund(t *testing.T) {
	b := resource.NewTCPWorkBudget(1)
	p := resource.NewPendingBudget(1, 1, 1)
	hold, err := p.Begin(99)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.End()
	policy := NewRulePolicy(1, 0, 0, nil)
	var dials atomic.Int32
	e := NewStreamEngine(StreamEngineConfig{RuleID: 1, Policy: policy, Dialer: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return nil, net.ErrClosed }})
	e.processTCP, e.pendingBudget = b, p
	release := make(chan struct{})
	unblock := leaseRelease(release)
	defer func() { unblock(); e.Close() }()
	raw := &leaseTestConn{closeStarted: make(chan struct{}), closeRelease: release}
	admitted := make(chan bool, 1)
	go func() { admitted <- e.Admit(raw, nil) }()
	leaseWait(t, raw.closeStarted)
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	if b.Used() != 1 || policy.ActiveConnections() != 1 || e.ActiveConnections() != 1 || dials.Load() != 0 {
		t.Fatal("rejection lost live ownership or dialed")
	}
	select {
	case <-done:
		t.Fatal("Close missed synchronous admission")
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	if <-admitted {
		t.Fatal("pending rejection accepted")
	}
	leaseWait(t, done)
	if b.Used() != 0 || policy.ActiveConnections() != 0 || e.ActiveConnections() != 0 || p.Stats().Used != 1 {
		t.Fatal("rejection leaked or released unrelated pending owner")
	}
}

type streamAddrBlockedConn struct {
	net.Conn
	entered, released   chan struct{}
	addrOnce, closeOnce sync.Once
}

func (c *streamAddrBlockedConn) RemoteAddr() net.Addr {
	c.addrOnce.Do(func() { close(c.entered) })
	<-c.released
	return c.Conn.RemoteAddr()
}
func (c *streamAddrBlockedConn) Close() error {
	c.closeOnce.Do(func() { close(c.released) })
	return c.Conn.Close()
}

func TestRF04StreamEngineCloseIncludesAdmissionBeforeWorkerLaunch(t *testing.T) {
	a, peer := net.Pipe()
	defer peer.Close()
	raw := &streamAddrBlockedConn{Conn: a, entered: make(chan struct{}), released: make(chan struct{})}
	var dials atomic.Int32
	e := NewStreamEngine(StreamEngineConfig{RuleID: 1, TargetAddr: "unused:1", Dialer: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return nil, net.ErrClosed }})
	e.processTCP = resource.NewTCPWorkBudget(1)
	e.pendingBudget = resource.NewPendingBudget(1, 1, 1)
	defer e.Close()
	admitted := make(chan struct{})
	go func() { e.Admit(raw, nil); close(admitted) }()
	leaseWait(t, raw.entered)
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	leaseWait(t, done)
	leaseWait(t, admitted)
	if dials.Load() != 0 || e.processTCP.Used() != 0 || e.pendingBudget.Stats().Used != 0 || e.ActiveConnections() != 0 {
		t.Fatal("close/admission boundary leaked or dialed")
	}
	next, remote := net.Pipe()
	defer remote.Close()
	if e.Admit(next, nil) {
		t.Fatal("closed engine accepted")
	}
	remote.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := remote.Read(make([]byte, 1)); err == nil {
		t.Fatal("rejected connection not closed")
	}
}

func TestRF04StreamEngineLateDialCloseRetainsOwnership(t *testing.T) {
	entered, releaseDial, releaseClose := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblockDial, unblockClose := leaseRelease(releaseDial), leaseRelease(releaseClose)
	raw := &leaseTestConn{closeStarted: make(chan struct{}), closeRelease: releaseClose}
	e := NewStreamEngine(StreamEngineConfig{RuleID: 3, TargetAddr: "late:1", Dialer: func(context.Context, string, string) (net.Conn, error) {
		close(entered)
		<-releaseDial
		return raw, nil
	}})
	e.processTCP = resource.NewTCPWorkBudget(1)
	e.pendingBudget = resource.NewPendingBudget(1, 1, 1)
	defer func() { unblockDial(); unblockClose(); e.Close() }()
	a, peer := net.Pipe()
	defer peer.Close()
	if !e.Admit(a, nil) {
		t.Fatal("admission failed")
	}
	leaseWait(t, entered)
	e.StopAdmission()
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	unblockDial()
	leaseWait(t, raw.closeStarted)
	if e.processTCP.Used() != 1 || e.policy.ActiveConnections() != 1 || e.pendingBudget.Stats().Used != 1 {
		t.Fatal("late target returned quota before disposal")
	}
	select {
	case <-done:
		t.Fatal("late Close was not joined")
	case <-time.After(20 * time.Millisecond):
	}
	unblockClose()
	leaseWait(t, done)
	if e.processTCP.Used() != 0 || e.policy.ActiveConnections() != 0 || e.pendingBudget.Stats().Used != 0 {
		t.Fatal("late disposal leaked")
	}
}

func TestRF04TCPAdapterConfigurationFreezesOnEngineAdmission(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := leaseRelease(release)
	f := NewTCPForwarderWithDialer(1, 0, "unused:1", func(context.Context, string, string) (net.Conn, error) {
		close(entered)
		<-release
		return nil, net.ErrClosed
	})
	defer func() { unblock(); f.Close() }()
	if err := f.SetPendingPeer("configured"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetRulePolicy(NewRulePolicy(1, 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	a, peer := net.Pipe()
	defer peer.Close()
	if !f.StreamEngine.Admit(a, nil) {
		t.Fatal("admission failed")
	}
	leaseWait(t, entered)
	if f.SetRulePolicy(nil) == nil || f.SetPendingPeer("changed") == nil {
		t.Fatal("active engine configuration changed")
	}
	f.StreamEngine.StopAdmission()
	if f.SetRulePolicy(nil) == nil || f.SetPendingPeer("changed") == nil {
		t.Fatal("retired engine configuration changed")
	}
}
