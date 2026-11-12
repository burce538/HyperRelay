package pool

import (
	"sync"
	"testing"
)

func TestBufferBudgetCapsConcurrentOwnership(t *testing.T) {
	budget := NewByteBudget(8 * BufferSize)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				if budget.TryAcquire(BufferSize) {
					if budget.Used() > budget.Limit() {
						t.Error("budget exceeded")
					}
					budget.Release(BufferSize)
				}
			}
		}()
	}
	wg.Wait()
	if budget.Used() != 0 || budget.Peak() > budget.Limit() {
		t.Fatalf("budget not returned: %d, peak %d", budget.Used(), budget.Peak())
	}
}
