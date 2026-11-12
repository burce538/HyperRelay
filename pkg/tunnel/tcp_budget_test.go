package tunnel

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/resource"
)

type budgetIOConn struct {
	net.Conn
	readEntered chan struct{}
	readRelease <-chan struct{}
	once        sync.Once
}

func (c *budgetIOConn) Read(b []byte) (int, error) {
	c.once.Do(func() { close(c.readEntered) })
	<-c.readRelease
	return 0, net.ErrClosed
}

type budgetFastConn struct{ net.Conn }

func (*budgetFastConn) Read(b []byte) (int, error)  { b[0] = 1; return 1, nil }
func (*budgetFastConn) Write(b []byte) (int, error) { return len(b), nil }
func (*budgetFastConn) Close() error                { return nil }

func TestRF03AuthorizedTCPBudgetHoldsInflightIOAfterClose(t *testing.T) {
	b := resource.NewTCPWorkBudget(1)
	s := NewServerSecurity(NewIdentity(), b)
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); s.Close() }()
	left, right := net.Pipe()
	defer right.Close()
	raw := &budgetIOConn{Conn: left, readEntered: make(chan struct{}), readRelease: release}
	req := authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}
	c, e := s.Dial(req, func(string, string) (net.Conn, error) { return raw, nil })
	if e != nil {
		t.Fatal(e)
	}
	readDone := make(chan struct{})
	go func() { c.Read(make([]byte, 1)); close(readDone) }()
	select {
	case <-raw.readEntered:
	case <-time.After(time.Second):
		t.Fatal("read did not start")
	}
	c.Close()
	var attempts atomic.Int32
	if next, e := s.Dial(req, func(string, string) (net.Conn, error) { attempts.Add(1); return nil, net.ErrClosed }); next != nil || e != resource.ErrTCPWorkCapacity || attempts.Load() != 0 || b.Used() != 1 {
		t.Fatal("live I/O stopped owning its process slot", e)
	}
	unblock()
	select {
	case <-readDone:
	case <-time.After(time.Second):
		t.Fatal("read did not exit")
	}
	if b.Used() != 0 {
		t.Fatal("last I/O did not release its process slot")
	}
	if _, e := s.Dial(req, func(string, string) (net.Conn, error) { attempts.Add(1); return nil, net.ErrClosed }); e != net.ErrClosed || attempts.Load() != 1 || b.Used() != 0 {
		t.Fatal("failed dial did not recover/return capacity", e)
	}
}

func TestRF03AuthorizedTCPBudgetNoAllocationPerIO(t *testing.T) {
	b := resource.NewTCPWorkBudget(1)
	s := NewServerSecurity(NewIdentity(), b)
	defer s.Close()
	alice := NewIdentity()
	s.Apply(testPolicy(alice, 7))
	c, e := s.Dial(authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533}, func(string, string) (net.Conn, error) { return &budgetFastConn{}, nil })
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	buf := make([]byte, 64)
	n := testing.AllocsPerRun(1000, func() { c.Read(buf); c.Write(buf) })
	if n != 0 || b.Used() != 1 {
		t.Fatal("process budget allocated per I/O or lost its slot", n)
	}
}
