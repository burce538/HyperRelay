package forwarder

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"hyperrelay/pkg/resource"
)

func TestRF04ShardsSameSourceSinglePlaceholder(t *testing.T) {
	var calls atomic.Int32
	entered := make(chan struct{})
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "held:1", Dialer: func(ctx context.Context, _, _ string) (net.Conn, error) {
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	defer e.Close()
	e.pendingBudget = resource.NewPendingBudget(8, 8, 8)
	addr := userBudgetAddr(1000)
	var send sync.WaitGroup
	for i := 0; i < 64; i++ {
		send.Add(1)
		go func() { defer send.Done(); e.HandlePacket([]byte("one"), addr, nil) }()
	}
	send.Wait()
	leaseWait(t, entered)
	shard := e.sessionTable.shard(getClientKey(addr))
	if !shard.mu.TryLock() {
		t.Fatal("dial holds shard lock")
	}
	shard.mu.Unlock()
	if !e.mu.TryLock() {
		t.Fatal("dial holds admission lock")
	}
	e.mu.Unlock()
	if calls.Load() != 1 || e.Stats().Sessions != 1 || e.Stats().Pending != 1 || e.ownedSessions.Load() != 1 || e.pendingBudget.Stats().Used != 1 {
		t.Fatal("duplicate placeholder or work", e.Stats(), calls.Load())
	}
	e.Close()
	if e.pendingBudget.Stats().Used != 0 || e.ownedSessions.Load() != 0 || e.Stats().QueuedBufferBytes != 0 {
		t.Fatal("single-source reclamation failed")
	}
}

func TestRF04ShardsPreserveRuleWideAdmissionCaps(t *testing.T) {
	for _, mode := range []string{"sessions", "pending"} {
		t.Run(mode, func(t *testing.T) {
			e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "held:1", Dialer: userBudgetHeldDial})
			defer e.Close()
			e.pendingBudget = resource.NewPendingBudget(64, 64, 64)
			want := 3
			e.maxSessions = 3
			e.maxPending = 64
			if mode == "pending" {
				want = 2
				e.maxSessions = 64
				e.maxPending = 2
			}
			var wg sync.WaitGroup
			for i := 0; i < 64; i++ {
				wg.Add(1)
				go func(port int) { defer wg.Done(); e.HandlePacket([]byte("bounded"), userBudgetAddr(port), nil) }(10000 + i)
			}
			wg.Wait()
			if e.Stats().Sessions != want || e.Stats().Pending != want || e.ownedSessions.Load() != int64(want) || e.pendingBudget.Stats().Used != int64(want) || e.Stats().ResourceDrops != uint64(64-want) {
				t.Fatal("shards bypassed shared cap", e.Stats())
			}
			e.Close()
			if e.ownedSessions.Load() != 0 || e.pendingBudget.Stats().Used != 0 || e.Stats().QueuedBufferBytes != 0 {
				t.Fatal("shared cap leaked")
			}
		})
	}
}

func TestRF04ShardHitIndependentOfOtherShardAndAdmissionGate(t *testing.T) {
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "unused:1"})
	a := userBudgetAddr(1000)
	b := userBudgetAddr(1001)
	for e.sessionTable.shard(getClientKey(a)) == e.sessionTable.shard(getClientKey(b)) {
		b.Port++
	}
	sa, sb := &UDPSession{sendQueue: make(chan queuedPacket, 1)}, &UDPSession{sendQueue: make(chan queuedPacket, 1)}
	testStoreUDPSession(e, getClientKey(a), sa)
	testStoreUDPSession(e, getClientKey(b), sb)
	blocked := e.sessionTable.shard(getClientKey(a))
	blocked.mu.Lock()
	e.mu.Lock()
	var once sync.Once
	unblock := func() { once.Do(func() { e.mu.Unlock(); blocked.mu.Unlock() }) }
	defer func() { unblock(); e.Close() }()
	done := make(chan struct{})
	go func() { e.HandlePacket([]byte("independent"), b, nil); close(done) }()
	leaseWait(t, done)
	packet := <-sb.sendQueue
	if string(packet.packet.Bytes()) != "independent" {
		t.Fatal("wrong session payload")
	}
	packet.packet.Release()
	unblock()
}

func TestRF04SessionKeysAndEngineNamespaces(t *testing.T) {
	a := &net.UDPAddr{IP: net.IP{127, 0, 0, 1}, Port: 1234}
	b := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}
	if getClientKey(a) != getClientKey(b) {
		t.Fatal("IPv4 representations split one source")
	}
	left := &net.UDPAddr{IP: net.ParseIP("fe80::1"), Port: 1234, Zone: "eth0"}
	right := &net.UDPAddr{IP: net.ParseIP("fe80::1"), Port: 1234, Zone: "eth1"}
	if getClientKey(left) == getClientKey(right) {
		t.Fatal("IPv6 zones merged")
	}
	shared := resource.NewPendingBudget(8, 8, 8)
	old := NewPacketEngine(PacketEngineConfig{RuleID: 7, TargetAddr: "old:1", Dialer: userBudgetHeldDial})
	next := NewPacketEngine(PacketEngineConfig{RuleID: 7, TargetAddr: "new:1", Dialer: userBudgetHeldDial})
	old.pendingBudget, next.pendingBudget = shared, shared
	defer old.Close()
	defer next.Close()
	old.HandlePacket([]byte("old"), left, nil)
	next.HandlePacket([]byte("new-a"), left, nil)
	next.HandlePacket([]byte("new-b"), right, nil)
	if old.sessionTable == next.sessionTable || old.Stats().Sessions != 1 || next.Stats().Sessions != 2 || shared.Stats().Used != 3 {
		t.Fatal("rule generation/zone namespace shared")
	}
	old.Close()
	if next.Stats().Sessions != 2 || next.ownedSessions.Load() != 2 || shared.Stats().Used != 2 {
		t.Fatal("old generation touched replacement")
	}
	next.Close()
	if shared.Stats().Used != 0 {
		t.Fatal("namespace owners leaked")
	}
}

func TestRF04ShardsLateOldCloseCannotEraseReplacement(t *testing.T) {
	entered, release, closeRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock, unblockClose := leaseRelease(release), leaseRelease(closeRelease)
	raw := &leaseTestConn{closeStarted: make(chan struct{}), closeRelease: closeRelease}
	var calls atomic.Int32
	e := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "held:1", Dialer: func(ctx context.Context, _, _ string) (net.Conn, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return raw, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	e.maxSessions = 2
	e.pendingBudget = resource.NewPendingBudget(8, 8, 8)
	defer func() { unblock(); unblockClose(); e.Close() }()
	addr := userBudgetAddr(1000)
	key := getClientKey(addr)
	e.HandlePacket([]byte("old"), addr, nil)
	leaseWait(t, entered)
	old := e.sessionTable.lookup(key)
	e.retireSession(key, old)
	e.HandlePacket([]byte("new"), addr, nil)
	next := e.sessionTable.lookup(key)
	if next == nil || next == old {
		t.Fatal("replacement not created")
	}
	unblock()
	leaseWait(t, raw.closeStarted)
	e.retireSession(key, old)
	e.HandlePacket([]byte("denied"), userBudgetAddr(1001), nil)
	if e.sessionTable.lookup(key) != next || e.ownedSessions.Load() != 2 || e.pendingBudget.Stats().Used != 2 || e.Stats().ResourceDrops != 1 {
		t.Fatal("late old owner deleted replacement or lost quota")
	}
	unblockClose()
	pendingEventually(t, func() bool { return e.ownedSessions.Load() == 1 && e.pendingBudget.Stats().Used == 1 })
	e.Close()
	if e.ownedSessions.Load() != 0 || e.pendingBudget.Stats().Used != 0 || e.Stats().QueuedBufferBytes != 0 {
		t.Fatal("late owner not reclaimed")
	}
}

func TestRF04ShardIdleScanAndDrainAllBuckets(t *testing.T) {
	e := NewPacketEngine(PacketEngineConfig{})
	defer e.Close()
	seen := make(map[*udpSessionShard]bool)
	for port := 1000; len(seen) < udpSessionShardCount && port < 65535; port++ {
		key := getClientKey(userBudgetAddr(port))
		shard := e.sessionTable.shard(key)
		if seen[shard] {
			continue
		}
		seen[shard] = true
		s := &UDPSession{sendQueue: make(chan queuedPacket, 1)}
		s.lastActive.Store(packetNow())
		if len(seen)%2 == 0 {
			s.lastActive.Store(packetStamp(time.Now().Add(-2 * time.Minute)))
		}
		testStoreUDPSession(e, key, s)
	}
	if len(seen) != udpSessionShardCount || e.Stats().Sessions != udpSessionShardCount {
		t.Fatal("hash did not cover shard set")
	}
	e.expireSessions(time.Now(), time.Minute)
	if e.Stats().Sessions != udpSessionShardCount/2 {
		t.Fatal("idle scan skipped shard or removed active session")
	}
	e.Close()
	for i := range e.sessionTable.shards {
		if e.sessionTable.shards[i].sessions != nil {
			t.Fatal("drain retained map")
		}
	}
	if e.Stats().Sessions != 0 {
		t.Fatal("drain retained sessions")
	}
	t.Logf("RF04_SHARD_LAYOUT table=%d shard=%d key=%d engine=%d shards=%d", unsafe.Sizeof(udpSessionTable{}), unsafe.Sizeof(udpSessionShard{}), unsafe.Sizeof(clientKey{}), unsafe.Sizeof(PacketEngine{}), udpSessionShardCount)
}

func TestRF04ShardListenerHandoffKeepsSourceAndSeparatesGeneration(t *testing.T) {
	target := func(tag byte) *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		go func() {
			var buf [64]byte
			for {
				n, a, err := c.ReadFromUDP(buf[:])
				if err != nil {
					return
				}
				c.WriteToUDP(append([]byte{tag}, buf[:n]...), a)
			}
		}()
		return c
	}
	m := NewListenerManager()
	m.budget = resource.NewListenerBudget(1)
	old, _ := NewUDPForwarder(9, 0, target('1').LocalAddr().String())
	defer old.Close()
	var oldBill, newBill atomic.Uint64
	l, err := old.PrepareListener(m, func(_ uint, n uint64) { oldBill.Add(n) })
	if err != nil {
		t.Fatal(err)
	}
	l.Activate()
	client, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.LocalAddr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	roundtrip := func(payload, want string) {
		t.Helper()
		client.SetDeadline(time.Now().Add(time.Second))
		if _, err := client.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		var b [64]byte
		n, err := client.Read(b[:])
		if err != nil || string(b[:n]) != want {
			t.Fatal("cross-generation response", string(b[:n]), err)
		}
	}
	roundtrip("a", "1a")
	oldSession := leaseFirst(old)
	pin := m.Pin("udp", 0)
	defer pin()
	old.Close()
	next, _ := NewUDPForwarder(9, 0, target('2').LocalAddr().String())
	defer next.Close()
	replacement, err := next.PrepareListener(m, func(_ uint, n uint64) { newBill.Add(n) })
	if err != nil {
		t.Fatal(err)
	}
	if !l.SameSocket(replacement) || old.sessionTable == next.sessionTable || m.budget.Used() != 1 {
		t.Fatal("handoff socket or namespace wrong")
	}
	replacement.Activate()
	pin()
	roundtrip("b", "2b")
	next.retireSession(getClientKey(client.LocalAddr().(*net.UDPAddr)), oldSession)
	roundtrip("c", "2c")
	next.Close()
	if oldBill.Load() != 3 || newBill.Load() != 6 || m.budget.Used() != 0 || next.ownedSessions.Load() != 0 {
		t.Fatal("handoff billing/reclamation failed", oldBill.Load(), newBill.Load())
	}
}

func TestRF04EngineListenerBindingCannotAliasTwoSockets(t *testing.T) {
	before := resource.ProcessListeners().Used()
	f, _ := NewUDPForwarder(1, 0, "127.0.0.1:9")
	defer f.Close()
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	original, path, work := f.listener, f.returnPath, f.listenerWork
	if err := f.Start(nil); err == nil {
		t.Fatal("one engine bound twice")
	}
	if f.listener != original || f.returnPath != path || f.listenerWork != work || resource.ProcessListeners().Used() != before+1 {
		t.Fatal("failed rebind changed original owner or leaked")
	}
	m := NewListenerManager()
	m.budget = resource.NewListenerBudget(1)
	if _, err := f.PrepareListener(m, nil); err == nil || m.budget.Used() != 0 {
		t.Fatal("manager rebind leaked or changed identity")
	}
	f.Close()
	if resource.ProcessListeners().Used() != before {
		t.Fatal("original listener quota lost after failed rebind")
	}
}
