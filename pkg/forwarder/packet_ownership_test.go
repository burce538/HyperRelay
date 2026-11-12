package forwarder

import (
	"net"
	"testing"

	"hyperrelay/pkg/pool"
)

func TestRF03PacketReturnsToCapturedBudgets(t *testing.T) {
	baseline := globalUDPBufferBudget.Used()
	f, _ := NewUDPForwarder(1, 0, "unused:1")
	defer f.Close()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	s := &UDPSession{sendQueue: make(chan queuedPacket, 1)}
	testStoreUDPSession(f.PacketEngine, getClientKey(addr), s)
	f.forwardPacket([]byte("owned"), addr, nil)
	p := <-s.sendQueue
	original := f.bufferBudget
	if string(p.packet.Bytes()) != "owned" || original.Used() != pool.PooledPacketBytes {
		t.Fatal("packet was not budgeted")
	}
	f.bufferBudget = pool.NewByteBudget(1) // No live producer; simulate component handoff/reconfiguration.
	p.packet.Release()
	p.packet.Release()
	if original.Used() != 0 || f.bufferBudget.Used() != 0 || globalUDPBufferBudget.Used() != baseline {
		t.Fatal("release followed the current forwarder instead of its ticket")
	}
}

func TestRF03PacketQueueRejectionReturnsOnlyRejectedOwnership(t *testing.T) {
	baseline := globalUDPBufferBudget.Used()
	f, _ := NewUDPForwarder(1, 0, "unused:1")
	defer f.Close()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}
	s := &UDPSession{sendQueue: make(chan queuedPacket, 1)}
	testStoreUDPSession(f.PacketEngine, getClientKey(addr), s)
	f.forwardPacket([]byte("first"), addr, nil)
	f.forwardPacket([]byte("reject"), addr, nil)
	if f.bufferBudget.Used() != pool.PooledPacketBytes || f.queueDrops.Load() != 1 {
		t.Fatal("full queue lost the accepted owner or leaked the rejected one")
	}
	(<-s.sendQueue).packet.Release()
	s.stopAdmission()
	f.forwardPacket([]byte("closed"), addr, nil)
	if f.bufferBudget.Used() != 0 || globalUDPBufferBudget.Used() != baseline || f.queueDrops.Load() != 2 {
		t.Fatal("closed queue retained packet ownership")
	}
}
