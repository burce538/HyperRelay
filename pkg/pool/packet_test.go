package pool

import (
	"bytes"
	"strconv"
	"sync"
	"testing"
)

func TestPacketBudgetRollbackAndAliases(t *testing.T) {
	a, b, c := NewByteBudget(2*PooledPacketBytes), NewByteBudget(2*PooledPacketBytes), NewByteBudget(0)
	if p, ok := BorrowPacket(1, a, b, c); ok {
		p.Release()
		t.Fatal("denied layer admitted")
	}
	if a.Used() != 0 || b.Used() != 0 {
		t.Fatal("partial reservation was not rolled back")
	}
	if _, ok := BorrowPacket(1, a, nil); ok || a.Used() != 0 {
		t.Fatal("nil layer retained a reservation")
	}
	if _, ok := BorrowPacket(1, a, b, a, b); ok || a.Used() != 0 || b.Used() != 0 {
		t.Fatal("unsupported layer count retained budgets")
	}
	p, ok := BorrowPacket(1, a, a)
	if !ok || a.Used() != PooledPacketBytes {
		t.Fatal("aliased budget charged twice")
	}
	p.Release()
	for _, size := range []int{-1, BufferSize + 1} {
		if _, ok := BorrowPacket(size, a); ok || a.Used() != 0 {
			t.Fatal("invalid payload admitted")
		}
	}
}

func TestPacketCapturesBudgetsAndFullCharge(t *testing.T) {
	budget := NewByteBudget(2 * PooledPacketBytes)
	original := budget
	p, ok := BorrowPacket(1400, budget)
	if !ok {
		t.Fatal("admission failed")
	}
	view := p.Bytes()[:1]
	view[0] = 42
	budget = NewByteBudget(PooledPacketBytes)
	copyOfTicket := p
	p.Release()
	copyOfTicket.Release()
	if original.Used() != 0 || budget.Used() != 0 || p.Bytes() != nil {
		t.Fatal("release used current budget, view length, or returned twice")
	}
	if PacketMetadataBytes <= 24 || PooledPacketBytes <= BufferSize {
		t.Fatal("ownership metadata omitted from charge")
	}
	t.Logf("packet_metadata_bytes=%d pooled_packet_bytes=%d", PacketMetadataBytes, PooledPacketBytes)
}

func TestPacketStaleGenerationCannotReleaseReusedOwner(t *testing.T) {
	// Model an already returned generation, without relying on sync.Pool reuse
	// order or retaining an object that is concurrently available in the pool.
	o := new(packetOwner)
	o.generation.Store(2)
	budget := NewByteBudget(PooledPacketBytes)
	held, ok := reservePacket(PooledPacketBytes, []*ByteBudget{budget})
	if !ok {
		t.Fatal("admission failed")
	}
	buf := GetBuffer()
	current := o.bind((*buf)[:64], buf, PooledPacketBytes, held)
	stale := Packet{owner: o, generation: 1}
	stale.Release()
	if stale.Bytes() != nil || len(current.Bytes()) != 64 || budget.Used() != PooledPacketBytes {
		t.Fatal("stale ticket affected the next checkout")
	}
	current.Release()
	current.Release()
	if budget.Used() != 0 {
		t.Fatal("new generation leaked its charge")
	}
}

func TestPacketConcurrentDuplicateRelease(t *testing.T) {
	budget := NewByteBudget(PooledPacketBytes)
	for round := 0; round < 100; round++ {
		p, ok := BorrowPacket(64, budget)
		if !ok {
			t.Fatal("admission failed")
		}
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); p.Release() }()
		}
		wg.Wait()
		if budget.Used() != 0 {
			t.Fatal("duplicate release leaked a charge")
		}
	}
}

func TestPacketCopyOwnsPayloadAndEmptyMetadata(t *testing.T) {
	budget := NewByteBudget(2 * (int64(BufferSize) + PacketMetadataBytes))
	for _, size := range []int{0, 1, 1400, 65507} {
		src := bytes.Repeat([]byte{7}, size)
		p, ok := CopyPacket(src, budget)
		if !ok {
			t.Fatal("admission failed")
		}
		if budget.Used() != int64(size)+PacketMetadataBytes {
			t.Fatal("incorrect copy charge")
		}
		if size > 0 {
			src[0] = 9
			if p.Bytes()[0] != 7 {
				t.Fatal("protocol input memory was retained without copying")
			}
		}
		_ = p.Bytes()[:0]
		p.Release()
		p.Release()
		if budget.Used() != 0 {
			t.Fatal("empty/short view changed the captured charge")
		}
	}
}

func TestPacketCapacityReturnsAfterRelease(t *testing.T) {
	b := NewByteBudget(PooledPacketBytes)
	for i := 0; i < 1000; i++ {
		p, ok := BorrowPacket(0, b)
		if !ok {
			t.Fatal("lost capacity")
		}
		if _, ok := BorrowPacket(0, b); ok {
			t.Fatal("empty packet bypassed capacity budget")
		}
		p.Release()
		next, ok := BorrowPacket(1, b)
		if !ok {
			t.Fatal("returned capacity unavailable")
		}
		p.Release()
		if b.Used() != PooledPacketBytes {
			t.Fatal("old ticket released a later packet")
		}
		next.Release()
	}
}

var packetBenchmarkByte byte

//go:noinline
func legacyPacketCopy(src []byte) []byte { p := make([]byte, len(src)); copy(p, src); return p }

// Isolated helper costs, not forwarding throughput or a whole-version A/B.
func BenchmarkRF03Packet(b *testing.B) {
	for _, size := range []int{0, 1400, 65507} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			for _, kind := range []string{"udp_legacy", "udp_ticket", "quic_legacy", "quic_ticket"} {
				b.Run(kind, func(b *testing.B) {
					src := bytes.Repeat([]byte{42}, size)
					global, local := NewByteBudget(128<<20), NewByteBudget(32<<20)
					b.ReportAllocs()
					b.SetBytes(int64(size))
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						switch kind {
						case "udp_legacy":
							global.TryAcquire(BufferSize)
							local.TryAcquire(BufferSize)
							p := GetBuffer()
							copy(*p, src)
							if size > 0 {
								packetBenchmarkByte ^= (*p)[size/2]
							}
							PutBuffer(p)
							local.Release(BufferSize)
							global.Release(BufferSize)
						case "udp_ticket":
							p, ok := BorrowPacket(size, global, local)
							if !ok {
								b.Fatal("budget refused")
							}
							copy(p.Bytes(), src)
							if size > 0 {
								packetBenchmarkByte ^= p.Bytes()[size/2]
							}
							p.Release()
						case "quic_legacy":
							cost := int64(size + 24)
							global.TryAcquire(cost)
							local.TryAcquire(cost)
							p := legacyPacketCopy(src)
							if size > 0 {
								packetBenchmarkByte ^= p[size/2]
							}
							local.Release(cost)
							global.Release(cost)
						case "quic_ticket":
							p, ok := CopyPacket(src, global, local)
							if !ok {
								b.Fatal("budget refused")
							}
							if size > 0 {
								packetBenchmarkByte ^= p.Bytes()[size/2]
							}
							p.Release()
						}
					}
					b.StopTimer()
					if global.Used() != 0 || local.Used() != 0 {
						b.Fatal("benchmark leaked budgets")
					}
				})
			}
		})
	}
}
