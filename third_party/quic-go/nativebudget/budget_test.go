package nativebudget

import (
	"sync"
	"testing"
)

func TestRF05NativeHierarchyRollbackAndReservation(t *testing.T) {
	parent := New(nil, 256)
	child := New(parent, 128)
	var claim Claim
	if !claim.AcquireReserve(child, 120) {
		t.Fatal("initial admission")
	}
	if child.TryAcquire(9) || parent.Stats().Used != 120 || child.Stats().Reserved != 120 {
		t.Fatal("rollback or reserve", parent.Stats(), child.Stats())
	}
	child.Retire()
	select {
	case <-child.Done():
		t.Fatal("live owner retired")
	default:
	}
	claim.Release()
	<-child.Done()
	if child.TryAcquire(1) || parent.Stats().Used != 0 || parent.Stats().Reserved != 0 {
		t.Fatal("retired scope reopened", parent.Stats())
	}
}
func TestRF05NativeConcurrentRetirement(t *testing.T) {
	for cycle := 0; cycle < 100; cycle++ {
		b := New(nil, 64)
		if !b.TryAcquire(1) {
			t.Fatal("fixture")
		}
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 100; j++ {
					if b.TryAcquire(1) {
						b.Release(1)
					}
				}
			}()
		}
		b.Retire()
		wg.Wait()
		select {
		case <-b.Done():
			t.Fatal("live scope returned early")
		default:
		}
		b.Release(1)
		<-b.Done()
		if b.Stats().Used != 0 || b.Stats().Peak > 64 || b.TryAcquire(1) {
			t.Fatal(b.Stats())
		}
	}
}
