package forwarder

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/resource"
)

type leaseTestConn struct {
	readStarted, writeStarted, closeStarted chan struct{}
	readRelease, writeRelease, closeRelease <-chan struct{}
	r, w, c                                 sync.Once
}

func (c *leaseTestConn) Read([]byte) (int, error) {
	c.r.Do(func() { close(c.readStarted) })
	<-c.readRelease
	return 0, io.EOF
}
func (c *leaseTestConn) Write(b []byte) (int, error) {
	c.w.Do(func() { close(c.writeStarted) })
	<-c.writeRelease
	return len(b), nil
}
func (c *leaseTestConn) Close() error {
	c.c.Do(func() { close(c.closeStarted); <-c.closeRelease })
	return nil
}
func (*leaseTestConn) LocalAddr() net.Addr              { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }
func (*leaseTestConn) RemoteAddr() net.Addr             { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2} }
func (*leaseTestConn) SetDeadline(time.Time) error      { return nil }
func (*leaseTestConn) SetReadDeadline(time.Time) error  { return nil }
func (*leaseTestConn) SetWriteDeadline(time.Time) error { return nil }
func leaseWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("owned worker did not reach its boundary")
	}
}
func leaseRelease(ch chan struct{}) func() {
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}
func testStoreUDPSession(e *PacketEngine, key clientKey, session *UDPSession) {
	shard := e.sessionTable.shard(key)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if shard.sessions == nil {
		shard.sessions = make(map[clientKey]*UDPSession)
	}
	shard.sessions[key] = session
}
func leaseFirst(f *UDPForwarder) *UDPSession {
	for i := range f.sessionTable.shards {
		shard := &f.sessionTable.shards[i]
		shard.mu.RLock()
		for _, session := range shard.sessions {
			shard.mu.RUnlock()
			return session
		}
		shard.mu.RUnlock()
	}
	return nil
}

func TestRF03PendingDialAndLateCloseRetainAdmission(t *testing.T) {
	baseline := globalUDPSessions.Current()
	dialEntered, dialRelease, closeRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblockDial, unblockClose := leaseRelease(dialRelease), leaseRelease(closeRelease)
	conn := &leaseTestConn{closeStarted: make(chan struct{}), closeRelease: closeRelease}
	f, _ := NewUDPForwarderWithDialer(1, 0, "owned:1", func(context.Context, string, string) (net.Conn, error) {
		close(dialEntered)
		<-dialRelease
		return conn, nil
	})
	f.policy = NewRulePolicy(1, 1, 0, nil)
	defer func() { unblockDial(); unblockClose(); f.Close() }()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	f.forwardPacket([]byte("pending"), addr, nil)
	leaseWait(t, dialEntered)
	s := leaseFirst(f)
	f.retireSession(getClientKey(addr), s)
	if f.policy.ActiveConnections() != 1 || globalUDPSessions.Current() != baseline+1 {
		t.Fatal("canceled but unfinished dial returned its admission early")
	}
	unblockDial()
	leaseWait(t, conn.closeStarted)
	if f.Stats().Pending != 1 || f.policy.ActiveConnections() != 1 {
		t.Fatal("late connection Close lost pending ownership")
	}
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("forwarder exited while late Close was blocked")
	default:
	}
	unblockClose()
	leaseWait(t, done)
	if f.policy.ActiveConnections() != 0 || globalUDPSessions.Current() != baseline || f.Stats().Pending != 0 || f.Stats().QueuedBufferBytes != 0 {
		t.Fatal("late dial resources leaked")
	}
}

func TestRF03UDPSenderAndReaderRetainSeparateOwnership(t *testing.T) {
	baseline := globalUDPSessions.Current()
	r, w, c := make(chan struct{}), make(chan struct{}), make(chan struct{})
	close(c) // Close returns immediately, while the third-party I/O ignores it.
	unblockRead, unblockWrite := leaseRelease(r), leaseRelease(w)
	conn := &leaseTestConn{readStarted: make(chan struct{}), writeStarted: make(chan struct{}), closeStarted: make(chan struct{}), readRelease: r, writeRelease: w, closeRelease: c}
	var dials atomic.Int32
	f, _ := NewUDPForwarderWithDialer(1, 0, "owned:1", func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return conn, nil })
	f.maxSessions = 1
	defer func() { unblockRead(); unblockWrite(); f.Close() }()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	f.forwardPacket([]byte("in flight"), addr, nil)
	leaseWait(t, conn.readStarted)
	leaseWait(t, conn.writeStarted)
	s := leaseFirst(f)
	f.retireSession(getClientKey(addr), s)
	if f.policy.ActiveConnections() != 1 || globalUDPSessions.Current() != baseline+1 || f.Stats().QueuedBufferBytes == 0 {
		t.Fatal("Close returned live I/O ownership or buffer early")
	}
	f.forwardPacket([]byte("second"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2), Port: 1001}, nil)
	if dials.Load() != 1 || f.Stats().ResourceDrops == 0 {
		t.Fatal("retiring session bypassed the per-rule session cap")
	}
	unblockWrite()
	deadline := time.Now().Add(time.Second)
	for f.Stats().QueuedBufferBytes != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if f.Stats().QueuedBufferBytes != 0 || f.policy.ActiveConnections() != 1 {
		t.Fatal("sender returned but reader ownership was lost")
	}
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("reader was not joined")
	default:
	}
	unblockRead()
	leaseWait(t, done)
	if f.policy.ActiveConnections() != 0 || globalUDPSessions.Current() != baseline {
		t.Fatal("reader lease leaked")
	}
}

func TestRF03AdmissionCapturesAddressAndOriginalPolicy(t *testing.T) {
	policy := NewRulePolicy(1, 1, 0, nil)
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
	l, denied := resource.Acquire(policy.admission(addr))
	if denied >= 0 {
		t.Fatal("initial admission failed")
	}
	addr.IP = net.IPv4(127, 0, 0, 2)
	l.Release()
	l.Release()
	if policy.ActiveConnections() != 0 || !policy.Acquire(addr) {
		t.Fatal("address mutation returned a different IP lease")
	}
	policy.Release(addr)
}

func TestRF03UDPCancellationCyclesReturnAllBudgets(t *testing.T) {
	baseline := globalUDPSessions.Current()
	for i := 0; i < 100; i++ {
		entered := make(chan struct{})
		f, _ := NewUDPForwarderWithDialer(1, 0, "owned:1", func(ctx context.Context, _, _ string) (net.Conn, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		f.forwardPacket([]byte("cancel"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}, nil)
		leaseWait(t, entered)
		f.Close()
		if f.policy.ActiveConnections() != 0 || globalUDPSessions.Current() != baseline || f.Stats().Pending != 0 || f.Stats().QueuedBufferBytes != 0 {
			t.Fatal("cancellation leaked budget in cycle", i)
		}
	}
}
