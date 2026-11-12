package forwarder

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daeuniverse/outbound/netproxy"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

func TestHP02ProviderWorkerRetainsBlockedIOAndRejectsNewWork(t *testing.T) {
	budget := resource.NewProviderPhysicalBudget(1)
	owner := newProviderOwner(budget, 1)
	unblock, alreadyClosed := make(chan struct{}), make(chan struct{})
	close(alreadyClosed)
	var once sync.Once
	unblockRead := func() { once.Do(func() { close(unblock) }) }
	raw := &leaseTestConn{readStarted: make(chan struct{}), readRelease: unblock, closeStarted: make(chan struct{}), closeRelease: alreadyClosed}
	c, err := owner.dial(context.Background(), rf05ProviderDial(func(context.Context, string, string) (netproxy.Conn, error) { return raw, nil }), "tcp", "target:1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { unblockRead(); owner.Close() }()
	conn := c.(*providerConn)
	view, release, err := relay.BorrowIO(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	readDone := make(chan struct{})
	go func() { view.Read(make([]byte, 1)); close(readDone) }()
	leaseWait(t, raw.readStarted)
	if conn.work.Load() != 2 {
		t.Fatal("provider worker repeated read reference")
	}
	closed := make(chan struct{})
	go func() { owner.Close(); close(closed) }()
	leaseWait(t, raw.closeStarted)
	if _, e := view.Write([]byte("late")); !errors.Is(e, net.ErrClosed) {
		t.Fatal("closed provider allowed write", e)
	}
	if _, _, e := relay.BorrowIO(conn); !errors.Is(e, net.ErrClosed) {
		t.Fatal("closed provider allowed worker", e)
	}
	if budget.Used() != 1 {
		t.Fatal("blocked provider reader refunded")
	}
	unblockRead()
	leaseWait(t, readDone)
	select {
	case <-closed:
		t.Fatal("provider forgot worker scope")
	default:
	}
	release()
	release()
	leaseWait(t, closed)
	if budget.Used() != 0 || owner.local.Used() != 0 {
		t.Fatal("provider quota leaked")
	}
}

func TestHP02ProviderWorkerAcquireCloseRace(t *testing.T) {
	for i := 0; i < 100; i++ {
		budget := resource.NewProviderPhysicalBudget(1)
		owner := newProviderOwner(budget, 1)
		left, right := net.Pipe()
		c, err := owner.dial(context.Background(), rf05ProviderDial(func(context.Context, string, string) (netproxy.Conn, error) { return left, nil }), "tcp", "target:1")
		if err != nil {
			t.Fatal(err)
		}
		start, closed := make(chan struct{}), make(chan struct{})
		go func() { <-start; owner.Close(); close(closed) }()
		close(start)
		view, release, err := relay.BorrowIO(c.(net.Conn))
		if err == nil {
			view.Close()
			if budget.Used() != 1 {
				t.Fatal("live worker refunded during close")
			}
			release()
		} else if !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
		leaseWait(t, closed)
		right.Close()
		if budget.Used() != 0 {
			t.Fatal("racing worker leaked quota")
		}
	}
}

// The ordinary methods intentionally fail: Engine must borrow before installing
// accounting/policy wrappers, then count actual writes on the borrowed view.
type hp02BorrowOnlyConn struct {
	net.Conn
	borrows  atomic.Int32
	released atomic.Bool
}

func (c *hp02BorrowOnlyConn) Read([]byte) (int, error)  { panic("unborrowed read") }
func (c *hp02BorrowOnlyConn) Write([]byte) (int, error) { panic("unborrowed write") }
func (c *hp02BorrowOnlyConn) BorrowIO() (net.Conn, func(), error) {
	c.borrows.Add(1)
	return &relay.WorkerIO{Conn: c.Conn, Owner: c}, func() { c.released.Store(true) }, nil
}

func TestHP02StreamEngineBorrowsBelowCountingAndPolicy(t *testing.T) {
	client, accepted := net.Pipe()
	target, remote := net.Pipe()
	spy := &hp02BorrowOnlyConn{Conn: target}
	engine := NewStreamEngine(StreamEngineConfig{RuleID: 88, TargetAddr: "target:1", Dialer: func(context.Context, string, string) (net.Conn, error) { return spy, nil }})
	defer engine.Close()
	defer client.Close()
	defer remote.Close()
	var billed atomic.Uint64
	if !engine.Admit(accepted, func(_ uint, n uint64) { billed.Add(n) }) {
		t.Fatal("admission")
	}
	client.SetDeadline(time.Now().Add(3 * time.Second))
	remote.SetDeadline(time.Now().Add(3 * time.Second))
	done := make(chan error, 1)
	go func() {
		b := make([]byte, 7)
		_, err := io.ReadFull(remote, b)
		if err == nil && string(b) != "request" {
			err = errors.New("bad request")
		}
		if err == nil {
			_, err = remote.Write([]byte("reply"))
		}
		done <- err
	}()
	if _, err := client.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 5)
	if _, err := io.ReadFull(client, b); err != nil || string(b) != "reply" {
		t.Fatal(string(b), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	client.Close()
	engine.Close()
	if spy.borrows.Load() != 1 || !spy.released.Load() || billed.Load() != 12 {
		t.Fatal("worker/accounting contract", spy.borrows.Load(), spy.released.Load(), billed.Load())
	}
}
