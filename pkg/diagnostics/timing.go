package diagnostics

import (
	"sync/atomic"
	"time"
)

// Fixed component stages, never client/endpoint labels or per-packet traces.
type Timing struct {
	count, total, max, last atomic.Uint64
	active                  atomic.Int64
}
type TimingStats struct {
	Count   uint64 `json:"count"`
	TotalNS uint64 `json:"total_ns"`
	MaxNS   uint64 `json:"max_ns"`
	LastNS  uint64 `json:"last_ns"`
	Active  int64  `json:"active"`
}
type Span struct {
	owner   *Timing
	started time.Time
}

func (t *Timing) Begin() Span {
	if !Enabled.Load() {
		return Span{}
	}
	t.active.Add(1)
	return Span{t, time.Now()}
}
func (s Span) End() {
	if s.owner != nil {
		s.owner.Observe(time.Since(s.started))
		s.owner.active.Add(-1)
	}
}
func (t *Timing) Observe(d time.Duration) {
	if d < 0 {
		return
	}
	n := uint64(d)
	t.count.Add(1)
	t.total.Add(n)
	t.last.Store(n)
	for p := t.max.Load(); n > p && !t.max.CompareAndSwap(p, n); p = t.max.Load() {
	}
}
func (t *Timing) Stats() TimingStats {
	return TimingStats{t.count.Load(), t.total.Load(), t.max.Load(), t.last.Load(), t.active.Load()}
}
