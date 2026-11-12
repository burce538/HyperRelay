package forwarder

import (
	"context"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/resource"
)

func TestRF03TCPProcessBudgetSharedAcrossRulesAndRetirement(t *testing.T) {
	b := resource.NewTCPWorkBudget(1)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var calls atomic.Int32
	f := NewTCPForwarderWithDialer(1, 0, "held:1", func(context.Context, string, string) (net.Conn, error) {
		calls.Add(1)
		close(entered)
		<-release
		return nil, net.ErrClosed
	})
	f.processTCP = b
	if e := f.Start(nil); e != nil {
		t.Fatal(e)
	}
	defer func() { unblock(); f.Close() }()
	var otherCalls atomic.Int32
	other := NewTCPForwarderWithDialer(2, 0, "other:1", func(context.Context, string, string) (net.Conn, error) { otherCalls.Add(1); return nil, net.ErrClosed })
	other.processTCP = b
	if e := other.Start(nil); e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	connect := func(f *TCPForwarder) net.Conn {
		c, e := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.listener.Addr().(*net.TCPAddr).Port)))
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	c := connect(f)
	defer c.Close()
	leaseWait(t, entered)
	f.StopAdmission()
	d := connect(other)
	defer d.Close()
	d.SetReadDeadline(time.Now().Add(time.Second))
	if _, e := d.Read(make([]byte, 1)); e == nil {
		t.Fatal("full process budget accepted a second rule")
	}
	if b.Used() != 1 || otherCalls.Load() != 0 || b.Denied() == 0 {
		t.Fatal("canceled but live work lost its capacity")
	}
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("hung dial was not retained")
	default:
	}
	unblock()
	leaseWait(t, done)
	if b.Used() != 0 {
		t.Fatal("closed rule retained its capacity")
	}
	d2 := connect(other)
	defer d2.Close()
	deadline := time.Now().Add(time.Second)
	for otherCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if otherCalls.Load() != 1 || calls.Load() != 1 {
		t.Fatal("available capacity did not recover")
	}
	other.Close()
	if b.Used() != 0 {
		t.Fatal("recovered connection leaked capacity")
	}
}

func TestRF03TCPPolicyRejectionRollsBackProcessSlot(t *testing.T) {
	b := resource.NewTCPWorkBudget(2)
	policy := NewRulePolicy(1, 0, 0, nil)
	if !policy.Acquire(nil) {
		t.Fatal("test policy unavailable")
	}
	defer policy.Release(nil)
	f := NewTCPForwarder(1, 0, "127.0.0.1:9")
	f.processTCP = b
	f.SetRulePolicy(policy)
	if e := f.Start(nil); e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	c, e := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.listener.Addr().(*net.TCPAddr).Port)))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(time.Second))
	c.Read(make([]byte, 1))
	f.Close()
	if b.Used() != 0 || b.Denied() != 0 || policy.ActiveConnections() != 1 {
		t.Fatal("policy refusal leaked a process reservation")
	}
}
