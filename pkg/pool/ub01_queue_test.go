package pool

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestUB01QueueSlotsLastPlace(t *testing.T) {
	var q QueueSlots
	var wins atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if q.TryAcquire(1) {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || q.Used() != 1 {
		t.Fatal(wins.Load(), q.Used())
	}
	q.Release()
	if q.Used() != 0 || !q.TryAcquire(1) {
		t.Fatal("reservation leaked")
	}
	q.Release()
}
