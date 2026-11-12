package forwarder

import (
	"bytes"
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/resource"
)

type packetReturnFunc func([]byte, *net.UDPAddr) (int, error)

func (f packetReturnFunc) WriteToUDP(b []byte, a *net.UDPAddr) (int, error) { return f(b, a) }

type packetReturned struct {
	data []byte
	addr net.UDPAddr
}

func TestRF04PacketEngineStandaloneDatagramsOwnBorrowedDataAndAddress(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	target := udpEchoTarget(t)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := leaseRelease(release)
	var dialOnce sync.Once
	returned := make(chan packetReturned, 8)
	path := packetReturnFunc(func(b []byte, a *net.UDPAddr) (int, error) {
		owned := *a
		owned.IP = append(net.IP(nil), a.IP...)
		returned <- packetReturned{append([]byte(nil), b...), owned}
		return len(b), nil
	})
	user := NewUserPolicy(1, 1, 0, pool.PooledPacketBytes)
	e := NewPacketEngine(PacketEngineConfig{RuleID: 27, TargetAddr: target.LocalAddr().String(), Policy: NewRulePolicy(1, 1, 0, user), ReturnPath: path,
		Dialer: func(ctx context.Context, _, addr string) (net.Conn, error) {
			dialOnce.Do(func() { close(entered); <-release })
			var d net.Dialer
			return d.DialContext(ctx, "udp4", addr)
		}})
	defer func() { unblock(); e.Close() }()
	var billed atomic.Uint64
	var wrongRule atomic.Bool
	traffic := func(rule uint, n uint64) {
		if rule != 27 {
			wrongRule.Store(true)
		}
		billed.Add(n)
	}
	source := &net.UDPAddr{IP: net.IP{127, 0, 0, 1}, Port: 2345, Zone: "original"}
	var expected uint64
	for i, size := range []int{7, 0, 1400, 60000} {
		payload := bytes.Repeat([]byte{byte(i + 1)}, size)
		want := append([]byte(nil), payload...)
		e.HandlePacket(payload, source, traffic)
		if i == 0 {
			leaseWait(t, entered)
		}
		for n := range payload {
			payload[n] = 255
		}
		if i == 0 {
			source.IP[3], source.Port, source.Zone = 99, 9999, "changed"
			unblock()
		}
		select {
		case got := <-returned:
			if !bytes.Equal(got.data, want) || !got.addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || got.addr.Port != 2345 || got.addr.Zone != "original" {
				t.Fatal("borrowed payload/address changed accepted datagram", len(got.data), got.addr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("complete return datagram missing", size)
		}
		source = &net.UDPAddr{IP: net.IP{127, 0, 0, 1}, Port: 2345, Zone: "original"}
		expected += uint64(size * 2)
		pendingEventually(t, func() bool { return e.Stats().QueuedBufferBytes == 0 })
	}
	e.Close()
	s := e.Stats()
	if wrongRule.Load() || billed.Load() != expected || s.ReceivedPackets != 4 || s.ForwardedPackets != 4 || s.ReturnPackets != 4 || s.Sessions != 0 || s.QueuedBufferBytes != 0 || user.ActiveConnections() != 0 || user.UDPBufferStats().Used != 0 {
		t.Fatal("standalone accounting/reclamation failed", billed.Load(), s)
	}
}

func TestRF04PacketEngineCloseJoinsSynchronousAdmission(t *testing.T) {
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "held:1", Dialer: userBudgetHeldDial})
	e.pendingBudget = resource.NewPendingBudget(2, 2, 2)
	e.mu.Lock()
	var unlockOnce sync.Once
	unlock := func() { unlockOnce.Do(e.mu.Unlock) }
	defer func() { unlock(); e.Close() }()
	handled := make(chan struct{})
	go func() { e.HandlePacket([]byte("admission"), userBudgetAddr(1000), nil); close(handled) }()
	pendingEventually(t, e.started.Load)
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("Close missed in-progress packet admission")
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	leaseWait(t, handled)
	leaseWait(t, done)
	if e.ownedSessions.Load() != 0 || e.pendingBudget.Stats().Used != 0 || e.Stats().QueuedBufferBytes != 0 {
		t.Fatal("admission/Close leaked resources")
	}
}

func TestRF04PacketEngineSlowReturnRetainsOwnerAndCallerPath(t *testing.T) {
	target := udpEchoTarget(t)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := leaseRelease(release)
	var pathClosed atomic.Bool
	path := &packetOwnedPath{write: func(b []byte, _ *net.UDPAddr) (int, error) { close(entered); <-release; return len(b), nil }, closed: &pathClosed}
	user := NewUserPolicy(1, 1, 0, pool.PooledPacketBytes)
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: target.LocalAddr().String(), Policy: user, ReturnPath: path})
	defer func() { unblock(); e.Close() }()
	var billed atomic.Uint64
	e.HandlePacket([]byte("return"), userBudgetAddr(1000), func(_ uint, n uint64) { billed.Add(n) })
	leaseWait(t, entered)
	e.StopAdmission() // Must not wait on the return-path I/O.
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	if user.ActiveConnections() != 1 || e.ownedSessions.Load() != 1 {
		t.Fatal("in-flight return lost admission")
	}
	select {
	case <-done:
		t.Fatal("Close did not join actual return write")
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	leaseWait(t, done)
	if pathClosed.Load() || user.ActiveConnections() != 0 || e.ownedSessions.Load() != 0 || billed.Load() != 12 {
		t.Fatal("path ownership, billing or reclamation failed", billed.Load())
	}
}

type packetOwnedPath struct {
	write  packetReturnFunc
	closed *atomic.Bool
}

func (p *packetOwnedPath) WriteToUDP(b []byte, a *net.UDPAddr) (int, error) { return p.write(b, a) }
func (p *packetOwnedPath) Close() error                                     { p.closed.Store(true); return nil }

func TestRF04PacketEngineConcurrentAdmissionCloseCycles(t *testing.T) {
	bytesBefore, _, sessionsBefore := UDPGlobalResources()
	for round := 0; round < 10; round++ {
		user := NewUserPolicy(4, 4, 0, 2*pool.PooledPacketBytes)
		e := NewPacketEngine(PacketEngineConfig{RuleID: uint(round + 1), TargetAddr: "held:1", Policy: user, Dialer: userBudgetHeldDial})
		e.pendingBudget = resource.NewPendingBudget(4, 4, 4)
		var producers sync.WaitGroup
		start := make(chan struct{})
		first := make(chan struct{}, 8)
		resume := make(chan struct{})
		for n := 0; n < 8; n++ {
			producers.Add(1)
			go func(port int) {
				defer producers.Done()
				<-start
				for i := 0; i < 32; i++ {
					e.HandlePacket([]byte("packet"), userBudgetAddr(port), nil)
					if i == 0 {
						first <- struct{}{}
						<-resume
					}
				}
			}(2000 + n)
		}
		close(start)
		for n := 0; n < 8; n++ {
			<-first
		}
		done := make(chan struct{})
		go func() { e.Close(); close(done) }()
		close(resume)
		producers.Wait()
		leaseWait(t, done)
		used, _, sessions := UDPGlobalResources()
		if used != bytesBefore || sessions != sessionsBefore || e.pendingBudget.Stats().Used != 0 || e.ownedSessions.Load() != 0 || user.ActiveConnections() != 0 || user.UDPBufferStats().Used != 0 || e.Stats().Sessions != 0 {
			t.Fatal("concurrent Close leaked", round)
		}
	}
}

func TestRF04PacketEngineConfigurationFreezesAndRejectsMalformedSources(t *testing.T) {
	f, _ := NewUDPForwarderWithDialer(1, 0, "held:1", userBudgetHeldDial)
	defer f.Close()
	if f.SetPendingPeer("configured") != nil || f.SetRulePolicy(NewRulePolicy(1, 0, 0, nil), NewLoadBalancer("round", []string{"held:1"})) != nil {
		t.Fatal("initial configuration failed")
	}
	for _, addr := range []*net.UDPAddr{nil, {IP: net.IP{1, 2}, Port: 1}, {IP: net.IPv4(127, 0, 0, 1), Port: -1}, {IP: net.IPv4(127, 0, 0, 1), Port: 65536}} {
		f.HandlePacket([]byte("bad"), addr, nil)
	}
	if f.Stats().ResourceDrops != 4 || f.started.Load() {
		t.Fatal("malformed source started work")
	}
	f.HandlePacket([]byte("valid"), userBudgetAddr(1000), nil)
	if f.SetPendingPeer("changed") == nil || f.SetRulePolicy(nil, nil) == nil || f.attachReturnPath(nil) == nil {
		t.Fatal("live configuration changed")
	}
	f.Close()
	if f.SetPendingPeer("changed") == nil || f.SetRulePolicy(nil, nil) == nil || f.attachReturnPath(nil) == nil {
		t.Fatal("retired configuration changed")
	}
}

func TestRF04PacketEngineShortReturnIsNotBilledAsCompletePacket(t *testing.T) {
	target := udpEchoTarget(t)
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: target.LocalAddr().String(), ReturnPath: packetReturnFunc(func(b []byte, _ *net.UDPAddr) (int, error) { return len(b) - 1, nil })})
	defer e.Close()
	var billed atomic.Uint64
	e.HandlePacket([]byte("complete"), userBudgetAddr(1000), func(_ uint, n uint64) { billed.Add(n) })
	pendingEventually(t, func() bool { return e.Stats().WriteErrors == 1 && e.ownedSessions.Load() == 0 })
	e.Close()
	if billed.Load() != 8 || e.Stats().ReturnPackets != 0 || e.Stats().QueuedBufferBytes != 0 {
		t.Fatal("short return counted as complete/billed", billed.Load())
	}
}

type packetBlockedLog struct {
	entered, release chan struct{}
	once             sync.Once
}

func (w *packetBlockedLog) Write(b []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return len(b), nil
}

func TestRF04PacketEngineRejectionLogDoesNotHoldStopGate(t *testing.T) {
	b := resource.NewPendingBudget(1, 1, 1)
	hold, err := b.Begin(99)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.End()
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "unused:1"})
	e.pendingBudget = b
	w := &packetBlockedLog{entered: make(chan struct{}), release: make(chan struct{})}
	unblock := leaseRelease(w.release)
	logger := logrus.StandardLogger()
	previous, level := logger.Out, logger.GetLevel()
	logger.SetOutput(w)
	logger.SetLevel(logrus.WarnLevel)
	handled := make(chan struct{})
	defer func() {
		unblock()
		leaseWait(t, handled)
		logger.SetOutput(previous)
		logger.SetLevel(level)
		e.Close()
	}()
	go func() { e.HandlePacket([]byte("rejected"), userBudgetAddr(1000), nil); close(handled) }()
	leaseWait(t, w.entered)
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	leaseWait(t, done)
	if e.ownedSessions.Load() != 0 || e.Stats().QueuedBufferBytes != 0 || b.Stats().Used != 1 {
		t.Fatal("rejection retained resources or refunded unrelated owner")
	}
}
