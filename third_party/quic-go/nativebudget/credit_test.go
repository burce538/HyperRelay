package nativebudget

import (
	"sync"
	"testing"
)

func TestHP04SharedReceiveAncestorDoesNotRetainIdleCredit(t *testing.T) {
	root := New(nil, 4096)
	transport := New(root, 4096)
	x, y := claimCredit(t, transport, 128), claimCredit(t, transport, 128)
	p := claimCredit(t, transport, 64)
	p.Release()
	if root.Stats().Used != 256 || transport.Stats().CachedLocal != 0 {
		t.Fatal("persistent receive batch retained unrelated credit")
	}
	child := New(transport, 2048)
	child.EnableCache()
	a, b, c := claimCredit(t, child, 128), claimCredit(t, child, 128), claimCredit(t, child, 128)
	c.Release()
	if child.Stats().CachedLocal != 128 {
		t.Fatal("child cache not enabled")
	}
	a.Release()
	b.Release()
	if root.Stats().Used != 256 {
		t.Fatal("child did not return to persistent ancestor baseline")
	}
	x.Release()
	y.Release()
}

func claimCredit(t *testing.T, b *Budget, n int64) *Claim {
	t.Helper()
	c := new(Claim)
	if !c.Acquire(b, n) {
		t.Fatal("credit admission")
	}
	return c
}

func TestHP04CreditHitPressureAndFinalRefund(t *testing.T) {
	root := New(nil, 4096)
	root.EnableCache()
	a := New(root, 4096)
	x, y, z := claimCredit(t, a, 128), claimCredit(t, a, 128), claimCredit(t, a, 128)
	z.Release()
	if a.Stats().CachedLocal != 128 || root.Stats().Used != 384 {
		t.Fatal("cached credit uncharged")
	}
	for i := 0; i < 1000; i++ {
		c := claimCredit(t, a, 128)
		if root.Stats().Used != 384 {
			t.Fatal("hit changed ancestor charge")
		}
		c.Release()
	}
	// Normal raw admission must reclaim the idle credit, not reject for it.
	if !root.TryAcquire(4096 - 256) {
		t.Fatal("raw pressure could not reclaim credits")
	}
	if a.Stats().Used != 256 || a.Stats().CachedLocal != 0 {
		t.Fatal("pressure touched live bytes")
	}
	root.Release(4096 - 256)
	x.Release()
	y.Release()
	if root.Stats().Used != 0 || len(root.creditOwners) != 0 {
		t.Fatal("final refund/index leaked")
	}
}

func TestHP04CreditMoveRollbackReservedAndRetirement(t *testing.T) {
	root := New(nil, 1024)
	root.EnableCache()
	parent := New(root, 1024)
	child := New(parent, 512)
	denied := New(parent, 0)
	a, b, c := claimCredit(t, parent, 128), claimCredit(t, parent, 128), claimCredit(t, parent, 128)
	c.Release()
	if a.MoveTo(denied) || a.Budget() != parent || root.Stats().Used != 384 {
		t.Fatal("failed move changed source")
	}
	if !a.MoveTo(child) || root.Stats().Used != 256 {
		t.Fatal("descendant move double charged ancestor", root.Stats())
	}
	// The 128 unused parent credit was refunded as its live owner count fell.
	if child.Stats().Used != 128 {
		t.Fatal("destination not charged")
	}
	parent.Retire()
	a.Release()
	b.Release()
	<-parent.Done()
	if root.Stats().Used != 0 {
		t.Fatal("moved owners leaked")
	}
	next := New(root, 512)
	var reserved Claim
	if !reserved.AcquireReserve(root, 128) || !reserved.MoveTo(next) {
		t.Fatal("reserve move")
	}
	if reserved.cached || next.Stats().Reserved != 128 {
		t.Fatal("fixed reserve entered payload cache")
	}
	reserved.Release()
	if root.Stats().Used != 0 || child.Stats().Reserved != 0 {
		t.Fatal("reserve move leaked")
	}
}

func TestHP04CreditSiblingTransferAndConcurrentRetire(t *testing.T) {
	for cycle := 0; cycle < 40; cycle++ {
		root := New(nil, 16384)
		root.EnableCache()
		a, b := New(root, 8192), New(root, 8192)
		c := claimCredit(t, a, 128)
		if !c.MoveTo(b) {
			t.Fatal("sibling move")
		}
		c.Release()
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 100; j++ {
					var c Claim
					if c.Acquire(a, 64) {
						c.Release()
					}
				}
			}()
		}
		a.Retire()
		wg.Wait()
		<-a.Done()
		if root.Stats().Used != 0 || len(root.creditOwners) != 0 {
			t.Fatal("retired credits leaked")
		}
	}
}
