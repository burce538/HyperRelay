// Package nativebudget accounts active native protocol storage. Charges cover
// backing capacity and conservative metadata allowances, not Go heap or RSS.
package nativebudget

import (
	"context"
	"sync"
	"sync/atomic"
)

type admissionError struct{}

func (admissionError) Error() string           { return "native protocol memory admission rejected" }
func (admissionError) AdmissionRejected() bool { return true }
func (admissionError) TargetFailure() bool     { return false }

var ErrCapacity error = admissionError{}

const retiredBit int64 = 1 << 62
const usageMask int64 = retiredBit - 1
const ProcessLimit int64 = 512 << 20
const PoolLimit int64 = 256 << 20
const ConnectionLimit int64 = 48 << 20
const ChannelLimit int64 = 8 << 20

// Process is shared by this project's smux and QUIC forks, including pre-CID
// receive buffers. Scopes retain their parent after removal from application indexes.
var Process = New(nil, ProcessLimit)

type Budget struct {
	parent               *Budget
	limit                int64
	used, peak, rejected atomic.Int64
	reserved             atomic.Int64

	done         chan struct{}
	once         sync.Once
	cacheEnabled bool // construction-time only
	credit       storageCredit
	creditMu     sync.Mutex // cold registration and pressure
	creditOwners map[*Budget]struct{}
}
type Stats struct {
	Used           int64 `json:"charged_bytes"`
	Reserved       int64 `json:"reserved_bytes"`
	Peak           int64 `json:"peak_charged_bytes"`
	Limit          int64 `json:"limit_bytes"`
	Rejected       int64 `json:"rejected"`
	CachedLocal    int64 `json:"local_cached_bytes"`
	CacheAvailable bool  `json:"cache_available"`
}

func New(parent *Budget, limit int64) *Budget {
	return &Budget{parent: parent, limit: limit, done: make(chan struct{}), cacheEnabled: parent != nil && parent.cacheEnabled}
}
func (b *Budget) TryAcquire(n int64) bool {
	if b == nil {
		return true
	}
	if !b.parent.TryAcquire(n) {
		b.rejected.Add(1)
		return false
	}
	if !b.acquireLocal(n) {
		b.parent.Release(n)
		return false
	}
	return true
}
func (b *Budget) acquireLocal(n int64) bool {
	if n < 0 || n > b.limit {
		b.rejected.Add(1)
		return false
	}
	reclaimed := false
	for old := b.used.Load(); ; old = b.used.Load() {
		used := old & usageMask
		if (old&retiredBit != 0 && used == 0) || used > b.limit-n {
			if !(old&retiredBit != 0 && used == 0) && !reclaimed {
				reclaimed = true
				if b.reclaimCredit() {
					continue
				}
			}
			b.rejected.Add(1)
			return false
		}
		if b.used.CompareAndSwap(old, old+n) {
			for p := b.peak.Load(); used+n > p && !b.peak.CompareAndSwap(p, used+n); p = b.peak.Load() {
			}
			return true
		}
	}
}
func (b *Budget) releaseLocal(n int64) {
	value := b.used.Add(-n)
	if n < 0 || value < 0 || value&usageMask > b.limit {
		panic("negative native memory budget")
	}
	if value == retiredBit {
		b.once.Do(func() { close(b.done) })
	}
}
func (b *Budget) Release(n int64) {
	if b == nil {
		return
	}
	b.releaseLocal(n)
	b.parent.Release(n)
}

// Moving a packet from a transport ancestor to a connection / stream adds only
// descendant charges. Its already-held process bytes never need double admission.
func (b *Budget) acquireBelow(ancestor *Budget, n int64) bool {
	if b == ancestor {
		return true
	}
	if !b.parent.acquireBelow(ancestor, n) {
		b.rejected.Add(1)
		return false
	}
	if !b.acquireLocal(n) {
		b.parent.releaseBelow(ancestor, n)
		return false
	}
	return true
}
func (b *Budget) releaseBelow(ancestor *Budget, n int64) {
	if b == ancestor {
		return
	}
	b.releaseLocal(n)
	b.parent.releaseBelow(ancestor, n)
}
func (b *Budget) reserveBelow(ancestor *Budget, n int64) {
	if b == ancestor {
		return
	}
	b.reserved.Add(n)
	b.parent.reserveBelow(ancestor, n)
}
func (b *Budget) Stats() Stats {
	s := Stats{Used: b.used.Load() & usageMask, Reserved: b.reserved.Load(), Peak: b.peak.Load(), Limit: b.limit, Rejected: b.rejected.Load()}
	if b.credit.mu.TryLock() {
		s.CachedLocal = b.credit.bytes
		s.CacheAvailable = true
		b.credit.mu.Unlock()
	}
	return s
}
func Parent(b *Budget) *Budget {
	if b == nil {
		return Process
	}
	return b
}

// Claim is embedded in the actual storage owner; it must not be copied while
// live. There is no timer-based refund or per-I/O lease allocation.
type Claim struct {
	budget   *Budget
	bytes    int64
	reserved bool
	kind     Kind
	cached   bool
}

func (c *Claim) Acquire(b *Budget, n int64) bool {
	if c.budget != nil {
		panic("live native claim reused")
	}
	b = Parent(b)
	if !b.AcquireCached(n) {
		return false
	}
	c.budget, c.bytes = b, n
	c.cached = b.cacheEnabled && !c.reserved
	BumpClass(c.kind, n)
	return true
}

// AcquireKind assigns the final category before publishing the byte charge.
func (c *Claim) AcquireKind(b *Budget, n int64, k Kind) bool {
	if c.budget != nil {
		panic("live native claim reused")
	}
	c.kind = k
	return c.Acquire(b, n)
}
func (c *Claim) Release() {
	if c.budget != nil {
		BumpClass(c.kind, -c.bytes)
		if c.reserved {
			c.budget.reserveDelta(-c.bytes)
		}
		if c.cached {
			c.budget.ReleaseCached(c.bytes)
		} else {
			c.budget.Release(c.bytes)
		}
		c.budget = nil
		c.bytes = 0
		c.reserved = false
		c.cached = false
	}
}
func (c *Claim) MoveTo(b *Budget) bool {
	if c.budget == nil || b == nil || b == c.budget {
		return true
	}
	for p := b; p != nil; p = p.parent {
		if p == c.budget {
			if !b.acquireBelow(c.budget, c.bytes) {
				return false
			}
			if c.reserved {
				b.reserveBelow(c.budget, c.bytes)
			}
			if c.cached {
				c.budget.detachCredit()
			}
			c.cached = b.cacheEnabled && !c.reserved
			if c.cached {
				b.adoptCredit()
			}
			c.budget = b
			return true
		}
	}
	if !b.TryAcquire(c.bytes) {
		return false
	}
	if c.reserved {
		b.reserveDelta(c.bytes)
		c.budget.reserveDelta(-c.bytes)
	}
	if c.cached {
		c.budget.detachCredit()
	}
	c.budget.Release(c.bytes)
	c.cached = b.cacheEnabled && !c.reserved
	if c.cached {
		b.adoptCredit()
	}
	c.budget = b
	return true
}
func (c *Claim) Budget() *Budget { return c.budget }

type contextKey struct{}

func WithContext(ctx context.Context, b *Budget) context.Context {
	return context.WithValue(ctx, contextKey{}, b)
}
func FromContext(ctx context.Context) *Budget { b, _ := ctx.Value(contextKey{}).(*Budget); return b }

func (b *Budget) reserveDelta(n int64) {
	if b == nil {
		return
	}
	b.reserved.Add(n)
	b.parent.reserveDelta(n)
}
func (c *Claim) AcquireReserve(b *Budget, n int64) bool {
	if c.budget != nil {
		panic("live native claim reused")
	}
	b = Parent(b)
	if !b.TryAcquire(n) {
		return false
	}
	c.budget, c.bytes = b, n
	BumpClass(c.kind, n)
	c.reserved = true
	c.budget.reserveDelta(n)
	return true
}
func (b *Budget) Retire() {
	for old := b.used.Load(); ; old = b.used.Load() {
		if b.used.CompareAndSwap(old, old|retiredBit) {
			break
		}
	}
	b.credit.mu.Lock()
	n := b.credit.bytes
	b.credit.bytes = 0
	if n > 0 {
		b.Release(n)
	}
	b.credit.mu.Unlock()
	if b.used.Load() == retiredBit {
		b.once.Do(func() { close(b.done) })
	}
}
func (b *Budget) Done() <-chan struct{} { return b.done }

type Kind uint8

const (
	General Kind = iota
	Packet
	StreamFrame
	SmuxBuffer
	SmuxState
	Sorter
	Datagram
	ClosedCID
	ReservedState
	SentHistory
	classCount
)

var classes [classCount]atomic.Int64

// ConfigureClassTracking is construction-time only, before any claims exist.
// The hard admission budgets never depend on these optional detail counters.
var classTracking = true

func ConfigureClassTracking(enabled bool) { classTracking = enabled }
func ClassTrackingEnabled() bool          { return classTracking }

func BumpClass(k Kind, n int64) {
	if classTracking {
		classes[k].Add(n)
	}
}
func (c *Claim) SetKind(k Kind) {
	if c.kind == k {
		return
	}
	if c.budget != nil {
		BumpClass(c.kind, -c.bytes)
		BumpClass(k, c.bytes)
	}
	c.kind = k
}
func ClassUsage() (result [classCount]int64) {
	for i := range classes {
		result[i] = classes[i].Load()
	}
	return
}

func ClassBreakdown() map[string]int64 {
	if !classTracking {
		return nil
	}
	names := [classCount]string{"other", "packet_buffers", "stream_frames", "smux_buffers", "smux_state", "sorter_metadata", "datagram_queues", "closed_cid", "reserved_state", "sent_history"}
	result := make(map[string]int64, len(names))
	for i, name := range names {
		result[name] = classes[i].Load()
	}
	return result
}
