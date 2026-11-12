package meter

import (
	"runtime"
	"sync"
	"testing"
)

func TestConcurrentDrainNeverLosesOrDuplicatesBytes(t *testing.T) {
	var c Counters
	var wg sync.WaitGroup
	done := make(chan struct{})
	totals := map[uint]uint64{}
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20000; i++ {
				c.Add(uint(i%64+1), 1)
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	collect := func() {
		for id, n := range c.Drain() {
			totals[id] += n
		}
	}
	for {
		select {
		case <-done:
			collect()
			goto finished
		default:
			collect()
			runtime.Gosched()
		}
	}
finished:
	var total uint64
	for _, n := range totals {
		total += n
	}
	if total != 160000 {
		t.Fatal("concurrent byte loss/duplication", total)
	}
	if c.Len() != 0 {
		t.Fatal("drained index not reclaimed")
	}
}
func TestChurnAndRestoreKeepOnlyOutstandingCounters(t *testing.T) {
	var c Counters
	for round := 0; round < 20; round++ {
		for i := uint(1); i <= 1000; i++ {
			c.Add(uint(round)*1000+i, 7)
		}
		m := c.Drain()
		if len(m) != 1000 || c.Len() != 0 {
			t.Fatal("historical zero entries retained")
		}
		for id, n := range m {
			c.Add(id, n)
		}
		var sum uint64
		for _, n := range c.Drain() {
			sum += n
		}
		if sum != 7000 || c.Len() != 0 {
			t.Fatal("failed persistence restore lost bytes")
		}
	}
}
