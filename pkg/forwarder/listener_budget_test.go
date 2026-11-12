package forwarder

import (
	"encoding/json"
	"net"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/resource"
	"testing"
	"unsafe"
)

func TestRF03ListenerBudgetSharedHandoffAndRealReaders(t *testing.T) {
	b := resource.NewListenerBudget(1)
	m, n := NewListenerManager(), NewListenerManager()
	m.budget = b
	n.budget = b
	l, e := m.Prepare("udp", 0)
	if e != nil {
		t.Fatal(e)
	}
	pin := m.Pin("udp", 0)
	l.Close()
	replacement, e := m.Prepare("udp", 0)
	if e != nil || !l.SameSocket(replacement) || b.Used() != 1 {
		t.Fatal("handoff charged twice", e)
	}
	if _, e = n.Prepare("tcp", 0); e != resource.ErrListenerCapacity {
		t.Fatal("manager bypassed process limit", e)
	}
	endpoint := replacement.endpoint
	endpoint.wg.Add(1)
	replacement.Close()
	done := make(chan struct{})
	go func() { pin(); close(done) }()
	pendingEventually(t, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return len(m.ports) == 0 })
	if b.Used() != 1 {
		t.Fatal("reader not joined before refund")
	}
	endpoint.wg.Done()
	leaseWait(t, done)
	if b.Used() != 0 {
		t.Fatal("reader refund missing")
	}
	next, e := n.Prepare("tcp", 0)
	if e != nil {
		t.Fatal(e)
	}
	next.Close()
	if b.Used() != 0 {
		t.Fatal("recovered listener leaked")
	}
}
func TestRF03ListenerBindFailureRollsBackBudget(t *testing.T) {
	m := NewListenerManager()
	m.budget = resource.NewListenerBudget(1)
	occupied, e := net.Listen("tcp", ":0")
	if e != nil {
		t.Fatal(e)
	}
	defer occupied.Close()
	if l, e := m.Prepare("tcp", occupied.Addr().(*net.TCPAddr).Port); e == nil {
		l.Close()
		t.Fatal("occupied listener bound")
	}
	if m.budget.Used() != 0 {
		t.Fatal("bind error leaked quota")
	}
	if _, e = m.Prepare("invalid", 0); e == nil || m.budget.Used() != 0 {
		t.Fatal("invalid network leaked")
	}
}
func TestRF03MemoryLayoutForwarder(t *testing.T) {
	f, _ := NewUDPForwarder(1, 0, "127.0.0.1:1")
	defer f.Close()
	user := NewUserPolicy(0, 0, 0, DefaultUserUDPBufferBytes)
	data := map[string]any{"packet_metadata": pool.PacketMetadataBytes, "pooled_packet_charge": pool.PooledPacketBytes, "buffer_capacity": pool.BufferSize, "queued_packet_slot": unsafe.Sizeof(queuedPacket{}), "udp_session_struct": unsafe.Sizeof(UDPSession{}), "udp_forwarder_struct": unsafe.Sizeof(UDPForwarder{}), "rule_policy_struct": unsafe.Sizeof(RulePolicy{}), "queue_slots": f.queueDepth, "rule_bytes": f.bufferBudget.Limit(), "process_packet_bytes": globalUDPBufferBudget.Limit(), "user_bytes": user.UDPBufferStats().Limit, "rule_sessions": f.maxSessions, "rule_pending": f.maxPending, "listener_readers": 2}
	data["packet_engine_struct"] = unsafe.Sizeof(PacketEngine{})
	raw, _ := json.Marshal(data)
	t.Log("RF03_FORWARDER_LAYOUT " + string(raw))
}
