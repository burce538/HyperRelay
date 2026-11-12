package forwarder

import (
	"context"
	"net"
	"hyperrelay/pkg/pool"
	"testing"
)

func TestUB01FullQueueRejectsBeforeStorage(t *testing.T) {
	f := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "test:1", Dialer: func(ctx context.Context, _, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }})
	f.queueDepth = 1
	f.bufferBudget = pool.NewByteBudget(pool.PooledPacketBytes)
	defer f.Close()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}
	f.HandlePacket([]byte("first"), addr, nil)
	for i := 0; i < 100; i++ {
		f.HandlePacket([]byte("drop"), addr, nil)
	}
	if f.queueDrops.Load() != 100 || f.resourceDrops.Load() != 0 || f.bufferBudget.Denied() != 0 {
		t.Fatal(f.Stats())
	}
	f.Close()
	if f.bufferBudget.Used() != 0 {
		t.Fatal("storage retained")
	}
}
func TestUB01ReservedProducerSeesClose(t *testing.T) {
	s := &UDPSession{sendQueue: make(chan queuedPacket, 1)}
	if !s.queueSlots.TryAcquire(1) {
		t.Fatal("reserve")
	}
	s.Close()
	if s.enqueueReserved(queuedPacket{}) {
		t.Fatal("published after close")
	}
	s.queueSlots.Release()
	if s.queueSlots.Used() != 0 {
		t.Fatal("reservation leaked")
	}
}
