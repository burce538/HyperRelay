package pool

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

const MaxPacketBudgetLayers = 3

// Packet is a transferable, single-owner view. Copies carry the same ticket,
// not extra references. Bytes is valid only until Release; callers must not
// read/write that view concurrently with Release. Duplicate/stale Release is
// harmless, including after its metadata object has been reused.
type Packet struct {
	owner      *packetOwner
	generation uint64
}

type packetOwner struct {
	generation atomic.Uint64 // odd: checked out; even: released
	data       []byte
	buffer     *[]byte // non-nil for pooled buffers
	budgets    [MaxPacketBudgetLayers]*ByteBudget
	cost       int64
	arena      *PacketArena
}

// These are active reservation charges, not process RSS: allocator rounding,
// unused queue slots and other protocol/worker buffers are mapped separately.
const PacketMetadataBytes = int64(unsafe.Sizeof(packetOwner{}) + unsafe.Sizeof(Packet{}))
const PooledPacketBytes = int64(BufferSize) + PacketMetadataBytes + int64(unsafe.Sizeof([]byte{}))
const SmallPacketBytes = int64(smallPacketBufferSize) + PacketMetadataBytes + int64(unsafe.Sizeof([]byte{}))

var packetOwners = sync.Pool{New: func() any { return new(packetOwner) }}

// reservePacket snapshots budget identities and rolls back partial admission.
// Aliased budget pointers are charged once. There is no per-packet closure or
// slice allocation; three layers cover process/user/rule or process/pool/channel.
func reservePacket(cost int64, budgets []*ByteBudget) (held [MaxPacketBudgetLayers]*ByteBudget, ok bool) {
	if cost < 0 || len(budgets) > MaxPacketBudgetLayers {
		return held, false
	}
	n := 0
	for _, b := range budgets {
		duplicate := false
		for i := 0; i < n; i++ {
			if held[i] == b {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		if b == nil || !b.TryAcquire(cost) {
			for i := n - 1; i >= 0; i-- {
				held[i].Release(cost)
			}
			return [MaxPacketBudgetLayers]*ByteBudget{}, false
		}
		held[n] = b
		n++
	}
	return held, true
}

func (o *packetOwner) bind(data []byte, buffer *[]byte, cost int64, budgets [MaxPacketBudgetLayers]*ByteBudget) Packet {
	o.data, o.buffer, o.cost, o.budgets = data, buffer, cost, budgets
	return Packet{owner: o, generation: o.generation.Add(1)}
}

// BorrowPacket preserves the fixed 66 KiB payload storage. Its charge includes
// that capacity, ownership metadata and the legacy pooled slice header.
func BorrowPacket(size int, budgets ...*ByteBudget) (Packet, bool) {
	if size < 0 || size > BufferSize {
		return Packet{}, false
	}
	held, ok := reservePacket(PooledPacketBytes, budgets)
	if !ok {
		return Packet{}, false
	}
	buf := GetBuffer()
	return packetOwners.Get().(*packetOwner).bind((*buf)[:size], buf, PooledPacketBytes, held), true
}

// CopyPacket retains the existing exact-length allocation for protocol receive
// payloads; no size buckets or framing changes are introduced.
func CopyPacket(src []byte, budgets ...*ByteBudget) (Packet, bool) {
	cost := int64(len(src)) + PacketMetadataBytes
	held, ok := reservePacket(cost, budgets)
	if !ok {
		return Packet{}, false
	}
	data := make([]byte, len(src))
	copy(data, src)
	return packetOwners.Get().(*packetOwner).bind(data, nil, cost, held), true
}

// AdoptPacket takes ownership of a standalone allocation on success. Pass the
// full buffer before slicing off its prefix so its backing capacity is charged.
func AdoptPacket(data []byte, prefix int, budgets ...*ByteBudget) (Packet, bool) {
	if prefix < 0 || prefix > len(data) {
		return Packet{}, false
	}
	cost := int64(cap(data)) + PacketMetadataBytes
	held, ok := reservePacket(cost, budgets)
	if !ok {
		return Packet{}, false
	}
	payload := data[prefix:len(data):len(data)]
	return packetOwners.Get().(*packetOwner).bind(payload, nil, cost, held), true
}

func (p Packet) Bytes() []byte {
	if p.owner == nil || p.generation&1 == 0 || p.owner.generation.Load() != p.generation {
		return nil
	}
	return p.owner.data
}

func (p Packet) Release() {
	o := p.owner
	if o == nil || p.generation&1 == 0 || !o.generation.CompareAndSwap(p.generation, p.generation+1) {
		return
	}
	if o.arena != nil {
		o.arena.put(o, p.generation == ^uint64(0))
		return
	}
	freePacketOwner(o, p.generation != ^uint64(0))
}

func freePacketOwner(o *packetOwner, recycle bool) {
	for i := len(o.budgets) - 1; i >= 0; i-- {
		if b := o.budgets[i]; b != nil {
			b.Release(o.cost)
			o.budgets[i] = nil
		}
	}
	if o.buffer != nil {
		if cap(*o.buffer) == smallPacketBufferSize {
			smallPacketBuffers.Put(o.buffer)
		} else {
			PutBuffer(o.buffer)
		}
	}
	o.data, o.buffer, o.cost, o.arena = nil, nil, 0, nil
	// Do not recycle an owner whose generation would wrap back to an old ticket.
	if recycle {
		packetOwners.Put(o)
	}
}
