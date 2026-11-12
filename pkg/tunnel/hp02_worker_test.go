package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

type hp02PacketPin struct {
	net.Conn
	borrowed bool
	released bool
}

func (c *hp02PacketPin) Read([]byte) (int, error)  { panic("unborrowed packet read") }
func (c *hp02PacketPin) Write([]byte) (int, error) { panic("unborrowed packet write") }
func (c *hp02PacketPin) BorrowIO() (net.Conn, func(), error) {
	c.borrowed = true
	return &relay.WorkerIO{Conn: c.Conn, Owner: c}, func() { c.released = true }, nil
}

func TestHP02PacketAdapterKeepsMessageChecksAndObservation(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(3 * time.Second))
	b.SetDeadline(time.Now().Add(3 * time.Second))
	pin := &hp02PacketPin{Conn: NewFramedPacketConn(a)}
	stats := &slotCounters{}
	channel := &legacyPacketChannel{conn: &observedConn{Conn: pin, stats: stats}, capabilities: PacketCapabilities{Mode: PacketReliableStream, MaxMessageSize: 65535, ReceiveBufferSize: 65535}}
	view, release, err := relay.BorrowIO(PacketConn(channel))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, e := view.Read(make([]byte, 4)); !errors.Is(e, io.ErrShortBuffer) {
		t.Fatal("short buffer bypass", e)
	}
	if _, e := view.Write(make([]byte, 65536)); !errors.Is(e, ErrPacketTooLarge) {
		t.Fatal("oversize bypass", e)
	}
	if _, ok := view.(interface{ CloseWrite() error }); ok {
		t.Fatal("packet adapter gained stream half-close")
	}
	peer := NewFramedPacketConn(b)
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 100)
		n, e := peer.Read(buf)
		if e == nil && string(buf[:n]) != "request" {
			e = errors.New("bad request")
		}
		if e == nil {
			_, e = peer.Write([]byte("reply"))
		}
		done <- e
	}()
	if n, e := view.Write([]byte("request")); e != nil || n != 7 {
		t.Fatal(n, e)
	}
	buf := make([]byte, 65535)
	if n, e := view.Read(buf); e != nil || string(buf[:n]) != "reply" {
		t.Fatal(n, e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	release()
	if !pin.borrowed || !pin.released || stats.writeBytes.Load() != 7 || stats.readBytes.Load() != 5 {
		t.Fatal("packet wrapper semantics changed")
	}
}

func TestHP02AuthorizedWorkersRetainTCPAndUDPThroughRevocation(t *testing.T) {
	for _, mode := range []byte{0, 1, 2} {
		t.Run(string(rune('0'+mode)), func(t *testing.T) {
			budget := resource.NewTCPWorkBudget(1)
			s := NewServerSecurity(NewIdentity(), budget)
			if mode != 0 {
				s.udpBudget = budget
			}
			alice := NewIdentity()
			policy := testPolicy(alice, 7)
			s.Apply(policy)
			unblock := make(chan struct{})
			var once sync.Once
			releaseRead := func() { once.Do(func() { close(unblock) }) }
			defer func() { releaseRead(); s.Close() }()
			raw := &budgetIOConn{Conn: &rf05Stream{}, readEntered: make(chan struct{}), readRelease: unblock}
			conn, err := s.Dial(authorizedRequest{peer: alice.PublicKey(), scope: 7, host: "127.0.0.1", port: 53533, mode: mode}, func(string, string) (net.Conn, error) { return raw, nil })
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			readIO, readDone, err := relay.BorrowIO(conn)
			if err != nil {
				t.Fatal(err)
			}
			defer readDone()
			writeIO, writeDone, err := relay.BorrowIO(conn)
			if err != nil {
				t.Fatal(err)
			}
			defer writeDone()
			c := conn.(*authorizedConn)
			if c.work.Load() != 3 {
				t.Fatal("worker pins not registered")
			}
			finished := make(chan struct{})
			go func() { readIO.Read(make([]byte, 1)); close(finished) }()
			pendingBoundary(t, raw.readEntered)
			if c.work.Load() != 3 {
				t.Fatal("read took another per-operation reference")
			}
			for i := 0; i < 100; i++ {
				if n, e := writeIO.Write([]byte("abc")); n != 3 || e != nil {
					t.Fatal(n, e)
				}
			}
			policy.Grants = nil
			s.Apply(policy)
			if _, e := writeIO.Write([]byte("revoked")); !errors.Is(e, ErrTunnelAuthorization) {
				t.Fatal("revoked worker admitted a write", e)
			}
			if _, _, e := relay.BorrowIO(conn); !errors.Is(e, ErrTunnelAuthorization) {
				t.Fatal("revoked owner admitted a worker", e)
			}
			conn.Close()
			writeDone()
			writeDone()
			if budget.Used() != 1 || c.work.Load() != 1 {
				t.Fatal("blocked reader refunded early", budget.Used(), c.work.Load())
			}
			releaseRead()
			pendingBoundary(t, finished)
			if budget.Used() != 1 {
				t.Fatal("scope returned before worker release")
			}
			readDone()
			readDone()
			if budget.Used() != 0 {
				t.Fatal("last worker leaked quota")
			}
		})
	}
}

func TestHP02PoolWorkerPreservesObservationAndActualRetirement(t *testing.T) {
	budget := resource.NewOutboundBudget(1, 1)
	entered, unblock := make(chan struct{}), make(chan struct{})
	var once sync.Once
	releaseRead := func() { once.Do(func() { close(unblock) }) }
	p, err := newBoundedMultiSessionPool("test", "endpoint:1", 1, func(context.Context, string, int) (Session, error) {
		return &rf05Session{makeConn: func() net.Conn { return &rf05Stream{entered: entered, release: unblock} }}, nil
	}, ClientOptions{DisablePrewarm: true, logicalLimit: 1, slotBudget: budget})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { releaseRead(); p.Close() }()
	original, err := p.OpenStream("target", 1)
	if err != nil {
		t.Fatal(err)
	}
	stats := &slotCounters{}
	view, release, err := relay.BorrowIO(&observedConn{Conn: original, stats: stats})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var channel *poolChannel
	p.channelMu.Lock()
	for c := range p.channels {
		channel = c
	}
	p.channelMu.Unlock()
	for i := 0; i < 100; i++ {
		if n, e := view.Write([]byte("abc")); n != 3 || e != nil {
			t.Fatal(n, e)
		}
	}
	if stats.writeBytes.Load() != 300 {
		t.Fatal("worker bypassed diagnostic accounting")
	}
	finished := make(chan struct{})
	go func() { view.Read(make([]byte, 1)); close(finished) }()
	pendingBoundary(t, entered)
	if channel.work.Load() != 2 {
		t.Fatal("read repeated the lifetime reference")
	}
	closed := make(chan struct{})
	go func() { p.Close(); close(closed) }()
	deadline := time.Now().Add(time.Second)
	for !channel.closed.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if _, _, e := relay.BorrowIO(original); !errors.Is(e, net.ErrClosed) {
		t.Fatal("closing pool admitted worker", e)
	}
	if budget.Stats().Reserved != 1 || p.logicalSlots[0].Load() != 1 {
		t.Fatal("pool refunded live worker")
	}
	releaseRead()
	pendingBoundary(t, finished)
	select {
	case <-closed:
		t.Fatal("Close returned before worker released")
	default:
	}
	release()
	release()
	pendingBoundary(t, closed)
	if budget.Stats().Reserved != 0 || p.logicalSlots[0].Load() != 0 {
		t.Fatal("pool worker leaked quota")
	}
}

func TestHP02PoolWorkerExitDoesNotRefundBlockedPhysicalClose(t *testing.T) {
	budget := resource.NewOutboundBudget(1, 1)
	unblock := make(chan struct{})
	var once sync.Once
	unblockClose := func() { once.Do(func() { close(unblock) }) }
	raw := &slowSecurityClose{Conn: &rf05Stream{}, entered: make(chan struct{}), release: unblock}
	p, err := newBoundedMultiSessionPool("test", "endpoint:1", 1, func(context.Context, string, int) (Session, error) {
		return &rf05Session{makeConn: func() net.Conn { return raw }}, nil
	}, ClientOptions{DisablePrewarm: true, slotBudget: budget})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { unblockClose(); p.Close() }()
	conn, err := p.OpenStream("target", 1)
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := relay.BorrowIO(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	closed := make(chan struct{})
	go func() { p.Close(); close(closed) }()
	pendingBoundary(t, raw.entered)
	release()
	if budget.Stats().Reserved != 1 || p.logicalSlots[0].Load() != 1 {
		t.Fatal("worker exit refunded blocked Close")
	}
	unblockClose()
	pendingBoundary(t, closed)
	if budget.Stats().Reserved != 0 {
		t.Fatal("physical close leaked quota")
	}
}
