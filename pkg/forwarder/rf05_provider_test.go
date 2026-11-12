package forwarder

import (
	"context"
	"errors"
	"github.com/daeuniverse/outbound/netproxy"
	"net"
	"hyperrelay/pkg/resource"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type rf05ProviderDial func(context.Context, string, string) (netproxy.Conn, error)

func (f rf05ProviderDial) DialContext(c context.Context, n, a string) (netproxy.Conn, error) {
	return f(c, n, a)
}
func TestRF05ProviderRawOwnerCapsAndActualReadExit(t *testing.T) {
	b := resource.NewProviderPhysicalBudget(1)
	o := newProviderOwner(b, 1)
	read, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	close(closed)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	raw := &leaseTestConn{readStarted: read, readRelease: release, closeStarted: make(chan struct{}), closeRelease: closed}
	dial := rf05ProviderDial(func(context.Context, string, string) (netproxy.Conn, error) { return raw, nil })
	c, err := o.dial(context.Background(), dial, "tcp", "proxy:1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { unblock(); o.Close() }()
	if _, err = o.dial(context.Background(), dial, "tcp", "proxy:1"); !resource.IsAdmissionRejected(err) {
		t.Fatal("provider cap bypass", err)
	}
	r := make(chan struct{})
	go func() { c.Read(make([]byte, 1)); close(r) }()
	leaseWait(t, read)
	done := make(chan struct{})
	go func() { o.Close(); close(done) }()
	leaseWait(t, raw.closeStarted)
	if b.Used() != 1 {
		t.Fatal("read ownership returned early")
	}
	select {
	case <-done:
		t.Fatal("owner forgot blocked read")
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	leaseWait(t, r)
	leaseWait(t, done)
	if b.Used() != 0 || o.local.Used() != 0 {
		t.Fatal("provider quota leaked")
	}
	if _, err = o.dial(context.Background(), dial, "tcp", "proxy:1"); !errors.Is(err, net.ErrClosed) {
		t.Fatal("closed provider dialed", err)
	}
}

type rf05ProviderCloser func() error

func (c rf05ProviderCloser) Close() error { return c() }
func TestRF05ProviderCloseJoinsBothDirectionsOnce(t *testing.T) {
	b := resource.NewProviderPhysicalBudget(1)
	o := newProviderOwner(b, 1)
	release, closed := make(chan struct{}), make(chan struct{})
	close(closed)
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	raw := &leaseTestConn{readStarted: make(chan struct{}), readRelease: release, closeStarted: make(chan struct{}), closeRelease: closed}
	c, e := o.dial(context.Background(), rf05ProviderDial(func(context.Context, string, string) (netproxy.Conn, error) { return raw, nil }), "tcp", "proxy:1")
	if e != nil {
		t.Fatal(e)
	}
	readDone := make(chan struct{})
	go func() { c.Read(make([]byte, 1)); close(readDone) }()
	leaseWait(t, raw.readStarted)
	var calls atomic.Int32
	closeBoth := ownedProviderClose(o, rf05ProviderCloser(func() error { calls.Add(1); <-raw.closeStarted; unblock(); return nil }))
	done := make(chan struct{})
	go func() { closeBoth(); close(done) }()
	leaseWait(t, done)
	leaseWait(t, readDone)
	closeBoth()
	if calls.Load() != 1 || b.Used() != 0 || o.local.Used() != 0 {
		t.Fatal("provider lifetime", calls.Load(), b.Used())
	}
}
