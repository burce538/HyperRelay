package pool

import "sync"

const smallPacketBufferSize = 2 * 1024

var smallPacketBuffers = sync.Pool{New: func() any {
	buf := make([]byte, smallPacketBufferSize)
	return &buf
}}

// PacketArena is one immutable budget domain. Reuse one already charged spare
// only while two other packets remain live. Idle sessions reserve nothing.
type PacketArena struct {
	mu      sync.Mutex
	budgets [MaxPacketBudgetLayers]*ByteBudget
	idle    *packetOwner
	live    int
	closed  bool
}

func NewPacketArena(budgets ...*ByteBudget) *PacketArena {
	if len(budgets) > MaxPacketBudgetLayers {
		return nil
	}
	a := &PacketArena{}
	n := 0
	for _, b := range budgets {
		if b == nil {
			return nil
		}
		duplicate := false
		for i := 0; i < n; i++ {
			if a.budgets[i] == b {
				duplicate = true
				break
			}
		}
		if !duplicate {
			a.budgets[n] = b
			n++
		}
	}
	for _, b := range a.budgets {
		if b != nil {
			b.cacheMu.Lock()
			if b.caches == nil {
				b.caches = make(map[*PacketArena]struct{})
			}
			b.caches[a] = struct{}{}
			b.cacheMu.Unlock()
		}
	}
	return a
}

func (a *PacketArena) Borrow(size int) (Packet, bool) {
	if a == nil || size < 0 || size > BufferSize {
		return Packet{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return Packet{}, false
	}
	cost := PooledPacketBytes
	if size <= smallPacketBufferSize {
		cost = SmallPacketBytes
	}
	o := a.idle
	if o != nil {
		a.idle = nil
		if o.cost != cost {
			freePacketOwner(o, true)
			o = nil
		}
	}
	if o == nil {
		var held [MaxPacketBudgetLayers]*ByteBudget
		n := 0
		for _, b := range a.budgets {
			if b != nil {
				held[n] = b
				n++
			}
		}
		var ok bool
		held, ok = reservePacket(cost, held[:n])
		if !ok {
			return Packet{}, false
		}
		o = packetOwners.Get().(*packetOwner)
		if cost == SmallPacketBytes {
			o.buffer = smallPacketBuffers.Get().(*[]byte)
		} else {
			o.buffer = GetBuffer()
		}
		o.cost = cost
		o.budgets = held
		o.arena = a
	}
	a.live++
	return o.bind((*o.buffer)[:size], o.buffer, o.cost, o.budgets), true
}

func (a *PacketArena) put(o *packetOwner, exhausted bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.live--
	if !exhausted && !a.closed && a.live >= 2 && a.idle == nil {
		a.idle = o
		return
	}
	freePacketOwner(o, !exhausted)
	if a.live < 2 && a.idle != nil {
		freePacketOwner(a.idle, true)
		a.idle = nil
	}
}

// Cold admission pressure only. Never wait on a borrower holding another arena.
func (a *PacketArena) trimIdle() bool {
	if !a.mu.TryLock() {
		return false
	}
	defer a.mu.Unlock()
	if a.idle == nil {
		return false
	}
	freePacketOwner(a.idle, true)
	a.idle = nil
	return true
}

func (a *PacketArena) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	if a.idle != nil {
		freePacketOwner(a.idle, true)
		a.idle = nil
	}
	a.mu.Unlock()
	for _, b := range a.budgets {
		if b != nil {
			b.cacheMu.Lock()
			delete(b.caches, a)
			b.cacheMu.Unlock()
		}
	}
}

// Low-frequency nonblocking observation; busy means unavailable, not zero use.
func (a *PacketArena) CachedBytes() (int64, bool) {
	if a == nil {
		return 0, true
	}
	if !a.mu.TryLock() {
		return 0, false
	}
	defer a.mu.Unlock()
	if a.idle != nil {
		return a.idle.cost, true
	}
	return 0, true
}
