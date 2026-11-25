package pool

import (
	"sync"
	"testing"
)

func arenaBorrow(t *testing.T, a *PacketArena) Packet {
	t.Helper()
	p, ok := a.Borrow(1400)
	if !ok {
		t.Fatal("arena admission")
	}
	return p
}

func TestHP03ArenaReuseStaleReturnAndDrainedRefund(t *testing.T) {
	b := NewByteBudget(4 * SmallPacketBytes)
	a := NewPacketArena(b, b)
	defer a.Close()
	x, y, z := arenaBorrow(t, a), arenaBorrow(t, a), arenaBorrow(t, a)
	stale := z
	z.Release()
	if n, ok := a.CachedBytes(); !ok || n != SmallPacketBytes || b.Used() != 3*SmallPacketBytes {
		t.Fatal("spare not held against captured quota")
	}
	for i := 0; i < 1000; i++ {
		p := arenaBorrow(t, a)
		if p.owner != stale.owner {
			t.Fatal("spare metadata not reused")
		}
		stale.Release()
		if len(p.Bytes()) != 1400 {
			t.Fatal("stale ticket released current packet")
		}
		p.Release()
	}
	n := testing.AllocsPerRun(1000, func() { p, _ := a.Borrow(1400); p.Release() })
	if n != 0 {
		t.Fatal("cache path allocated", n)
	}
	x.Release()
	y.Release()
	if b.Used() != 0 {
		t.Fatal("drained arena retained quota")
	}
}

func TestHP03PressureReclaimsOnlyIdleAcrossBudgetDomains(t *testing.T) {
	process, user, rule := NewByteBudget(3*SmallPacketBytes), NewByteBudget(3*SmallPacketBytes), NewByteBudget(3*SmallPacketBytes)
	a := NewPacketArena(process, user, rule)
	defer a.Close()
	x, y, z := arenaBorrow(t, a), arenaBorrow(t, a), arenaBorrow(t, a)
	z.Release()
	// A different owner can admit only after the same process's spare is evicted.
	other := NewPacketArena(process, NewByteBudget(SmallPacketBytes))
	defer other.Close()
	p := arenaBorrow(t, other)
	if len(x.Bytes()) != 1400 || len(y.Bytes()) != 1400 || rule.Used() != 2*SmallPacketBytes || process.Used() != 3*SmallPacketBytes {
		t.Fatal("pressure reclaimed live storage or crossed accounting domains")
	}
	p.Release()
	x.Release()
	y.Release()
	if process.Used() != 0 || user.Used() != 0 || rule.Used() != 0 {
		t.Fatal("pressure refund leaked")
	}
}

func TestHP03CloseHoldsLivePacketsAndRollback(t *testing.T) {
	b, denied := NewByteBudget(3*SmallPacketBytes), NewByteBudget(0)
	a := NewPacketArena(b, denied)
	if _, ok := a.Borrow(1); ok || b.Used() != 0 {
		t.Fatal("failed refill retained partial budget")
	}
	a.Close()
	for i := 0; i < 100; i++ {
		a := NewPacketArena(b)
		x, y, z := arenaBorrow(t, a), arenaBorrow(t, a), arenaBorrow(t, a)
		z.Release()
		a.Close()
		if b.Used() != 2*SmallPacketBytes {
			t.Fatal("close refunded live packets")
		}
		if _, ok := a.Borrow(1); ok {
			t.Fatal("closed arena admitted")
		}
		x.Release()
		x.Release()
		y.Release()
		if b.Used() != 0 {
			t.Fatal("late release leaked")
		}
	}
	if len(b.caches) != 0 {
		t.Fatal("closed arenas retained registration")
	}
}

func TestHP03ConcurrentBorrowCloseAndReturns(t *testing.T) {
	b := NewByteBudget(32 * SmallPacketBytes)
	for cycle := 0; cycle < 40; cycle++ {
		a := NewPacketArena(b)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 100; j++ {
					p, ok := a.Borrow(1400)
					if ok {
						p.Release()
						p.Release()
					}
				}
			}()
		}
		a.Close()
		wg.Wait()
		if b.Used() != 0 {
			t.Fatal("close race leaked")
		}
	}
}

func TestPacketArenaMixedSizesAndBudget(t *testing.T) {
	limit := 2*SmallPacketBytes + PooledPacketBytes
	process, user, rule := NewByteBudget(limit), NewByteBudget(limit), NewByteBudget(limit)
	a := NewPacketArena(process, user, rule)
	defer a.Close()
	empty, ok := a.Borrow(0)
	if !ok || empty.Bytes() == nil || len(empty.Bytes()) != 0 {
		t.Fatal("empty datagram lost")
	}
	edge, ok := a.Borrow(smallPacketBufferSize)
	if !ok || cap(edge.Bytes()) != smallPacketBufferSize {
		t.Fatal("small bucket boundary")
	}
	spare := arenaBorrow(t, a)
	spare.Release()
	if got, ok := a.CachedBytes(); !ok || got != SmallPacketBytes {
		t.Fatal("expected a small spare")
	}
	large, ok := a.Borrow(BufferSize)
	if !ok || len(large.Bytes()) != BufferSize {
		t.Fatal("large packet could not replace cached small storage")
	}
	spare.Release()
	if process.Used() != limit || user.Used() != limit || rule.Used() != limit {
		t.Fatal("mixed buckets charged incorrectly")
	}
	if _, ok := a.Borrow(smallPacketBufferSize + 1); ok {
		t.Fatal("large packet bypassed budget")
	}
	a.Close()
	large.Release()
	edge.Release()
	empty.Release()
	if process.Used() != 0 || user.Used() != 0 || rule.Used() != 0 {
		t.Fatal("mixed buckets leaked a reservation")
	}
}
