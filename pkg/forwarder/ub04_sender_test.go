package forwarder

import (
	"context"
	"net"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
	"testing"
	"time"
)

type ub04Writer struct {
	net.Conn
	calls   int
	packets []string
	partial bool
	delay   bool
}

func (c *ub04Writer) PacketBatchMode() relay.PacketBatchMode { return relay.PacketNative }
func (c *ub04Writer) WritePacketBatch(p [][]byte, _ []byte) (int, error) {
	c.calls++
	n := len(p)
	if c.partial && c.calls == 1 {
		n = 1
	}
	for _, b := range p[:n] {
		c.packets = append(c.packets, string(b))
	}
	return n, nil
}
func (c *ub04Writer) Write(p []byte) (int, error) {
	c.calls++
	c.packets = append(c.packets, string(p))
	if c.delay {
		time.Sleep(40 * time.Millisecond)
	}
	return len(p), nil
}
func ub04Session(t *testing.T, f *PacketEngine, arrivals []int64) *UDPSession {
	t.Helper()
	f.packetArena.Store(pool.NewPacketArena(globalUDPBufferBudget, f.bufferBudget))
	t.Cleanup(func() { f.packetArena.Load().Close() })
	s := &UDPSession{ctx: context.Background(), sendQueue: make(chan queuedPacket, 16)}
	for i, a := range arrivals {
		p, ok := f.packetArena.Load().Borrow(1)
		if !ok {
			t.Fatal("budget")
		}
		p.Bytes()[0] = byte('a' + i)
		if !s.enqueuePacket(queuedPacket{packet: p, queuedAt: a}) {
			t.Fatal("enqueue")
		}
	}
	close(s.sendQueue)
	return s
}
func TestUB04NativePartialPrefixIsNotReplayedAndBillsExactly(t *testing.T) {
	f := NewPacketEngine(PacketEngineConfig{})
	s := ub04Session(t, f, []int64{packetNow(), packetNow(), packetNow()})
	w := &ub04Writer{partial: true}
	var billed uint64
	if e := f.sendPackets(w, s, func(_ uint, n uint64) { billed += n }); e != nil {
		t.Fatal(e)
	}
	if w.calls != 2 || len(w.packets) != 3 || w.packets[0] != "a" || w.packets[1] != "b" || w.packets[2] != "c" || billed != 3 || s.queueSlots.Used() != 0 {
		t.Fatal(w.calls, w.packets, billed, s.queueSlots.Used())
	}
	f.packetArena.Load().Close()
	if f.bufferBudget.Used() != 0 {
		t.Fatal("storage retained")
	}
}
func TestUB04SerialWriteRefreshesExpiryAfterBlockedFirstPacket(t *testing.T) {
	f := NewPacketEngine(PacketEngineConfig{})
	s := ub04Session(t, f, []int64{packetNow(), packetNow() - int64(DefaultUDPPacketMaxWait) + int64(20*time.Millisecond)})
	w := &ub04Writer{delay: true}
	// Unknown wrapper deliberately hides optional batching; serial must refresh.
	serial := struct{ net.Conn }{w}
	if e := f.sendPackets(serial, s, nil); e != nil {
		t.Fatal(e)
	}
	if len(w.packets) != 1 || f.expiredDrops.Load() != 1 || s.queueSlots.Used() != 0 {
		t.Fatal(w.packets, f.expiredDrops.Load(), s.queueSlots.Used())
	}
}
