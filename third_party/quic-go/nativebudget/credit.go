package nativebudget

import "sync"

const maxCachedCredit int64 = 64 << 10

type storageCredit struct {
	mu         sync.Mutex
	bytes      int64
	live       int
	registered bool
}

// EnableCache is a construction-time option inherited by subsequently created
// children. Existing raw TryAcquire / Release semantics remain unchanged.
func (b *Budget) EnableCache() { b.cacheEnabled = true }

// AcquireCached consumes already paid local credit first. No ancestor budget
// operation is needed on a hit. Missing bytes are admitted normally, not rounded
// up to an entire connection/channel allocation.
func (b *Budget) AcquireCached(n int64) bool {
	if b == nil || !b.cacheEnabled {
		return b.TryAcquire(n)
	}
	b.credit.mu.Lock()
	defer b.credit.mu.Unlock()
	if n < 0 {
		return b.TryAcquire(n)
	}
	missing := n - b.credit.bytes
	if missing < 0 {
		missing = 0
	}
	if (missing > 0 || n == 0) && !b.TryAcquire(missing) {
		return false
	}
	used := n - missing
	b.credit.bytes -= used
	b.credit.live++
	return true
}

func (b *Budget) registerCredit() {
	if b.credit.registered {
		return
	}
	b.credit.registered = true
	for p := b; p != nil; p = p.parent {
		p.creditMu.Lock()
		if p.creditOwners == nil {
			p.creditOwners = make(map[*Budget]struct{})
		}
		p.creditOwners[b] = struct{}{}
		p.creditMu.Unlock()
	}
}

// detach transfers a live claim out of this cache domain without refunding the
// claim's actual bytes. Used by MoveTo after destination admission succeeds.
func (b *Budget) detachCredit() { b.returnCredit(0, false) }
func (b *Budget) adoptCredit()  { b.credit.mu.Lock(); b.credit.live++; b.credit.mu.Unlock() }

func (b *Budget) returnCredit(n int64, cache bool) {
	b.credit.mu.Lock()
	defer b.credit.mu.Unlock()
	b.credit.live--
	if b.credit.live < 0 {
		panic("negative native credit owners")
	}
	keep := int64(0)
	limit := maxCachedCredit
	if b.limit/8 < limit {
		limit = b.limit / 8
	}
	if cache && b.credit.live >= 2 && b.used.Load()&retiredBit == 0 {
		keep = limit - b.credit.bytes
		if keep > n {
			keep = n
		}
		if keep < 0 {
			keep = 0
		}
	}
	if keep > 0 {
		b.credit.bytes += keep
		b.registerCredit()
	}
	refund := n - keep
	if b.credit.live < 2 {
		refund += b.credit.bytes
		b.credit.bytes = 0
	}
	if refund > 0 {
		b.Release(refund)
	}
	if b.credit.live == 0 && b.credit.registered {
		for p := b; p != nil; p = p.parent {
			p.creditMu.Lock()
			delete(p.creditOwners, b)
			p.creditMu.Unlock()
		}
		b.credit.registered = false
	}
}

func (b *Budget) ReleaseCached(n int64) {
	if b == nil || !b.cacheEnabled {
		b.Release(n)
		return
	}
	b.returnCredit(n, true)
}

func (b *Budget) trimCredit() bool {
	if !b.credit.mu.TryLock() {
		return false
	}
	defer b.credit.mu.Unlock()
	n := b.credit.bytes
	if n == 0 {
		return false
	}
	b.credit.bytes = 0
	b.Release(n)
	return true
}
func (b *Budget) reclaimCredit() bool {
	b.creditMu.Lock()
	defer b.creditMu.Unlock()
	freed := false
	for owner := range b.creditOwners {
		if owner.trimCredit() {
			freed = true
		}
	}
	return freed
}
