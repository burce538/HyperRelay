// Package meter owns in-memory byte deltas, independently of their journal.
package meter

import (
	"sync"
	"sync/atomic"
)

type entry struct {
	refs  atomic.Int64
	bytes atomic.Uint64
}
type Counters struct{ entries sync.Map }

// Producer pins one rule's counter for a known producer lifetime. It may be
// shared by the owning runtime's workers. It must not be copied; Release must
// run only after all those workers have returned from their last Add. Drain
// remains concurrent. Unknown/short-lived callers use Counters.Add instead.
type Producer struct {
	entry *entry
	once  sync.Once
}

func (c *Counters) Bind(id uint) *Producer {
	if id == 0 {
		return nil
	}
	for {
		value, ok := c.entries.Load(id)
		if !ok {
			value, _ = c.entries.LoadOrStore(id, &entry{})
		}
		e := value.(*entry)
		r := e.refs.Load()
		if r < 0 {
			c.entries.CompareAndDelete(id, e)
			continue
		}
		if e.refs.CompareAndSwap(r, r+1) {
			return &Producer{entry: e}
		}
	}
}

// Add's steady path is one byte atomic: no map lookup or per-call reference.
// The owning runtime, rather than each I/O operation, provides quiescence.
func (p *Producer) Add(n uint64) {
	if p != nil && n != 0 {
		p.entry.bytes.Add(n)
	}
}

func (p *Producer) Release() {
	if p != nil {
		p.once.Do(func() { p.entry.refs.Add(-1) })
	}
}

// A collector retires an entry only when no producer holds it. A producer that
// loaded a retired pointer retries; it can never add into a detached counter.
func (c *Counters) Add(id uint, n uint64) {
	if id == 0 || n == 0 {
		return
	}
	for {
		value, ok := c.entries.Load(id)
		if !ok {
			value, _ = c.entries.LoadOrStore(id, &entry{})
		}
		e := value.(*entry)
		r := e.refs.Load()
		if r < 0 {
			c.entries.CompareAndDelete(id, e)
			continue
		}
		if !e.refs.CompareAndSwap(r, r+1) {
			continue
		}
		e.bytes.Add(n)
		e.refs.Add(-1)
		return
	}
}
func (c *Counters) Drain() map[uint]uint64 {
	out := make(map[uint]uint64)
	c.entries.Range(func(key, value any) bool {
		e := value.(*entry)
		var n uint64
		if e.refs.CompareAndSwap(0, -1) {
			n = e.bytes.Swap(0)
			c.entries.CompareAndDelete(key, e)
		} else if e.refs.Load() >= 0 {
			// Live producers pin identity, not unflushed bytes. Atomic Swap
			// transfers each increment to exactly one collector as before.
			n = e.bytes.Swap(0)
		}
		if n > 0 {
			out[key.(uint)] += n
		}
		return true
	})
	return out
}
func (c *Counters) Value(id uint) (uint64, bool) {
	v, ok := c.entries.Load(id)
	if !ok {
		return 0, false
	}
	return v.(*entry).bytes.Load(), true
}
func (c *Counters) Len() int {
	n := 0
	c.entries.Range(func(_, _ any) bool { n++; return true })
	return n
}
