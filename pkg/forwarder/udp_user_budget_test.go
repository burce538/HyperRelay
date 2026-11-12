package forwarder

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/pool"
)

func userBudgetForwarder(t *testing.T, id uint, parent *RulePolicy, dial DialFunc) *UDPForwarder {
	t.Helper()
	f, e := NewUDPForwarderWithDialer(id, 0, "budget:1", dial)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.SetRulePolicy(NewRulePolicy(0, 0, 0, parent), NewLoadBalancer("round", []string{"budget:1"})); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
func userBudgetAddr(port int) *net.UDPAddr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}
func userBudgetHeldDial(ctx context.Context, _, _ string) (net.Conn, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRF03UDPUserBytesSharedAcrossRulesAndIndependentUsers(t *testing.T) {
	baseline := globalUDPBufferBudget.Used()
	cost := pool.PooledPacketBytes
	user := NewUserPolicy(0, 0, 0, 2*cost)
	other := NewUserPolicy(0, 0, 0, cost)
	a, b, c := userBudgetForwarder(t, 1, user, userBudgetHeldDial), userBudgetForwarder(t, 2, user, userBudgetHeldDial), userBudgetForwarder(t, 3, other, userBudgetHeldDial)
	var billed atomic.Uint64
	traffic := func(_ uint, n uint64) { billed.Add(n) }
	a.forwardPacket([]byte("a"), userBudgetAddr(1000), traffic)
	b.forwardPacket([]byte("b"), userBudgetAddr(1000), traffic)
	if user.UDPBufferStats().Used != 2*cost || a.Stats().QueuedBufferBytes != cost || b.Stats().QueuedBufferBytes != cost {
		t.Fatal("rules did not share user byte owner")
	}
	b.forwardPacket([]byte("denied"), userBudgetAddr(1000), traffic)
	if b.Stats().ResourceDrops != 1 || b.Stats().QueuedBufferBytes != cost || globalUDPBufferBudget.Used() != baseline+2*cost {
		t.Fatal("user rejection leaked partial process/rule charge")
	}
	c.forwardPacket([]byte("other"), userBudgetAddr(1000), traffic)
	if other.UDPBufferStats().Used != cost || c.Stats().ResourceDrops != 0 {
		t.Fatal("one user blocked independent user")
	}
	a.Close()
	if user.UDPBufferStats().Used != cost {
		t.Fatal("closing one rule returned sibling bytes")
	}
	b.Close()
	c.Close()
	if user.UDPBufferStats().Used != 0 || other.UDPBufferStats().Used != 0 || globalUDPBufferBudget.Used() != baseline || billed.Load() != 0 {
		t.Fatal("close leaked or billed rejected/unsent bytes")
	}
}
func TestRF03UDPUserBytesRollbackAtRuleAndQueueBounds(t *testing.T) {
	baseline := globalUDPBufferBudget.Used()
	cost := pool.PooledPacketBytes
	for _, queueBound := range []bool{false, true} {
		user := NewUserPolicy(0, 0, 0, 3*cost)
		f := userBudgetForwarder(t, 1, user, userBudgetHeldDial)
		if queueBound {
			f.queueDepth = 1
		} else {
			f.bufferBudget = pool.NewByteBudget(cost)
		}
		f.forwardPacket([]byte("one"), userBudgetAddr(1000), nil)
		f.forwardPacket([]byte("two"), userBudgetAddr(1000), nil)
		s := f.Stats()
		if user.UDPBufferStats().Used != cost || s.QueuedBufferBytes != cost || globalUDPBufferBudget.Used() != baseline+cost {
			t.Fatal("partial admission/queue rejection leaked user bytes", queueBound, s)
		}
		if queueBound && s.QueueDrops != 1 || !queueBound && s.ResourceDrops != 1 {
			t.Fatal("wrong drop source", s)
		}
		f.Close()
		if user.UDPBufferStats().Used != 0 || globalUDPBufferBudget.Used() != baseline {
			t.Fatal("close leaked", queueBound)
		}
	}
}
func TestRF03UDPUserBytesHoldThroughWriteAfterClose(t *testing.T) {
	baseline := globalUDPBufferBudget.Used()
	cost := pool.PooledPacketBytes
	user := NewUserPolicy(0, 0, 0, cost)
	r, w, c := make(chan struct{}), make(chan struct{}), make(chan struct{})
	close(c)
	unread, unwrite := leaseRelease(r), leaseRelease(w)
	raw := &leaseTestConn{readStarted: make(chan struct{}), writeStarted: make(chan struct{}), closeStarted: make(chan struct{}), readRelease: r, writeRelease: w, closeRelease: c}
	f := userBudgetForwarder(t, 1, user, func(context.Context, string, string) (net.Conn, error) { return raw, nil })
	defer func() { unread(); unwrite(); f.Close() }()
	f.forwardPacket([]byte("writing"), userBudgetAddr(1000), nil)
	leaseWait(t, raw.writeStarted)
	leaseWait(t, raw.readStarted)
	sess := leaseFirst(f)
	f.retireSession(getClientKey(userBudgetAddr(1000)), sess)
	if user.UDPBufferStats().Used != cost || f.Stats().QueuedPackets != 0 {
		t.Fatal("dequeued in-flight write lost budget")
	}
	other := userBudgetForwarder(t, 2, user, userBudgetHeldDial)
	other.forwardPacket([]byte("denied"), userBudgetAddr(1001), nil)
	if other.Stats().ResourceDrops != 1 || user.UDPBufferStats().Used != cost {
		t.Fatal("Close bypassed user limit")
	}
	unwrite()
	pendingEventually(t, func() bool { return user.UDPBufferStats().Used == 0 })
	unread()
	f.Close()
	other.Close()
	if globalUDPBufferBudget.Used() != baseline {
		t.Fatal("write budget leaked")
	}
}
func TestRF03UDPUserBytesExpiryReturnsOriginalOwnerWithoutBilling(t *testing.T) {
	cost := pool.PooledPacketBytes
	user := NewUserPolicy(0, 0, 0, cost)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := leaseRelease(release)
	left, right := net.Pipe()
	defer right.Close()
	f := userBudgetForwarder(t, 1, user, func(context.Context, string, string) (net.Conn, error) { close(entered); <-release; return left, nil })
	defer func() { unblock(); f.Close() }()
	var billed atomic.Uint64
	f.forwardPacket([]byte("expired"), userBudgetAddr(1000), func(_ uint, n uint64) { billed.Add(n) })
	leaseWait(t, entered)
	// Set the already-held test packet's age beyond the production five seconds.
	sess := leaseFirst(f)
	p := <-sess.sendQueue
	p.queuedAt = packetStamp(time.Now().Add(-DefaultUDPPacketMaxWait - time.Second))
	sess.sendQueue <- p
	unblock()
	pendingEventually(t, func() bool { return f.Stats().ExpiredDrops == 1 && user.UDPBufferStats().Used == 0 })
	if billed.Load() != 0 || f.Stats().Sessions != 1 || f.lb.udpFailedUntil[0] != 0 {
		t.Fatal("expiry billed/retired/poisoned target")
	}
	f.Close()
}
func TestRF03UDPUserBytesConcurrentCyclesReclaim(t *testing.T) {
	baseline := globalUDPBufferBudget.Used()
	cost := pool.PooledPacketBytes
	for cycle := 0; cycle < 25; cycle++ {
		user := NewUserPolicy(0, 0, 0, 4*cost)
		fs := make([]*UDPForwarder, 4)
		var wg sync.WaitGroup
		for i := range fs {
			fs[i] = userBudgetForwarder(t, uint(i+1), user, userBudgetHeldDial)
			wg.Add(1)
			go func(f *UDPForwarder) {
				defer wg.Done()
				for n := 0; n < 16; n++ {
					f.forwardPacket([]byte("cycle"), userBudgetAddr(1000), nil)
				}
			}(fs[i])
		}
		wg.Wait()
		if s := user.UDPBufferStats(); s.Used > 4*cost || s.Peak > 4*cost {
			t.Fatal("user cap exceeded", s)
		}
		for _, f := range fs {
			wg.Add(1)
			go func() { defer wg.Done(); f.Close() }()
		}
		wg.Wait()
		if s := user.UDPBufferStats(); s.Used != 0 || globalUDPBufferBudget.Used() != baseline {
			t.Fatal("cycle leaked", cycle, s)
		}
	}
}
func TestRF03UDPUserBytesLegacyAndFrozenCapture(t *testing.T) {
	cost := pool.PooledPacketBytes
	user := NewUserPolicy(0, 0, 0, cost)
	f := userBudgetForwarder(t, 1, user, userBudgetHeldDial)
	// The runtime captures one stable pointer, and Packet captures it again.
	original := user.udpBuffers
	user.udpBuffers = pool.NewByteBudget(2 * cost)
	f.forwardPacket([]byte("captured"), userBudgetAddr(1000), nil)
	if original.Used() != cost || user.udpBuffers.Used() != 0 {
		t.Fatal("runtime budget identity changed")
	}
	f.Close()
	if original.Used() != 0 || user.udpBuffers.Used() != 0 {
		t.Fatal("refund used replacement budget")
	}
	legacy := userBudgetForwarder(t, 2, nil, userBudgetHeldDial)
	legacy.forwardPacket([]byte("legacy"), userBudgetAddr(1000), nil)
	if legacy.Stats().QueuedBufferBytes != cost || legacy.userBufferBudget != nil {
		t.Fatal("unidentified rule lost existing guards")
	}
	legacy.Close()
}

func BenchmarkRF03UserUDPBuffer(b *testing.B) {
	for _, layers := range []int{2, 3} {
		name := "process_rule"
		if layers == 3 {
			name = "process_user_rule"
		}
		b.Run(name, func(b *testing.B) {
			process, user, rule := pool.NewByteBudget(128<<20), pool.NewByteBudget(64<<20), pool.NewByteBudget(32<<20)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var p pool.Packet
				var ok bool
				if layers == 3 {
					p, ok = pool.BorrowPacket(1400, process, user, rule)
				} else {
					p, ok = pool.BorrowPacket(1400, process, rule)
				}
				if !ok {
					b.Fatal("admission rejected")
				}
				p.Bytes()[0] = byte(i)
				p.Release()
			}
			b.StopTimer()
			if process.Used() != 0 || user.Used() != 0 || rule.Used() != 0 {
				b.Fatal("benchmark leaked")
			}
		})
	}
}
