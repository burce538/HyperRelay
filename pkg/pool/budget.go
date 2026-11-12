package pool

import (
	"sync"
	"sync/atomic"
)

// ByteBudget accounts owned buffers, including a buffer currently in I/O.
type ByteBudget struct {
	limit   int64
	used    atomic.Int64
	peak    atomic.Int64
	denied  atomic.Uint64
	cacheMu sync.Mutex // registration / pressure only
	caches  map[*PacketArena]struct{}
}

func NewByteBudget(limit int64) *ByteBudget { return &ByteBudget{limit: limit} }
func (b *ByteBudget) TryAcquire(bytes int64) bool {
	if bytes < 0 || bytes > b.limit {
		b.denied.Add(1)
		return false
	}
	reclaimed := false
	for {
		old := b.used.Load()
		next := old + bytes
		if next < old || next > b.limit {
			if !reclaimed {
				reclaimed = true
				b.cacheMu.Lock()
				freed := false
				for a := range b.caches {
					if a.trimIdle() {
						freed = true
					}
				}
				b.cacheMu.Unlock()
				if freed {
					continue
				}
			}
			b.denied.Add(1)
			return false
		}
		if b.used.CompareAndSwap(old, next) {
			for p := b.peak.Load(); next > p && !b.peak.CompareAndSwap(p, next); p = b.peak.Load() {
			}
			return true
		}
	}
}
func (b *ByteBudget) Release(bytes int64) {
	if b.used.Add(-bytes) < 0 {
		panic("negative buffer budget")
	}
}
func (b *ByteBudget) Used() int64    { return b.used.Load() }
func (b *ByteBudget) Peak() int64    { return b.peak.Load() }
func (b *ByteBudget) Limit() int64   { return b.limit }
func (b *ByteBudget) Denied() uint64 { return b.denied.Load() }
