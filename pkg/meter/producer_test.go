package meter

import (
	"runtime"
	"sync"
	"testing"
)

func TestBoundProducerDrainsWhileLiveWithoutLosingBytes(t *testing.T) {
	var c Counters
	p := c.Bind(41)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 10000; n++ {
				p.Add(3)
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	var total uint64
	for {
		for _, n := range c.Drain() {
			total += n
		}
		if c.Len() != 1 {
			t.Fatal("live producer lost counter identity")
		}
		select {
		case <-done:
			goto finished
		default:
			runtime.Gosched()
		}
	}
finished:
	p.Release()
	for _, n := range c.Drain() {
		total += n
	}
	if total != 240000 || c.Len() != 0 {
		t.Fatal("lost/duplicated bytes or retained history", total, c.Len())
	}
}

func TestBoundGenerationsAndCheckpointRestoreSharePendingBytes(t *testing.T) {
	var c Counters
	old, current := c.Bind(7), c.Bind(7)
	old.Add(5)
	first := c.Drain()[7]
	if first != 5 || c.Len() != 1 {
		t.Fatal("live generation not flushed", first)
	}
	old.Release()
	old.Release()
	current.Add(7)
	c.Add(7, first) // original failed-checkpoint recovery path
	if got := c.Drain()[7]; got != 12 || c.Len() != 1 {
		t.Fatal("restore/generation bytes lost", got)
	}
	current.Release()
	if len(c.Drain()) != 0 || c.Len() != 0 {
		t.Fatal("empty retired identity retained")
	}
}

func TestBoundFinalBytesAndDifferentRulesRetireWithoutHistoricalGrowth(t *testing.T) {
	var c Counters
	var total uint64
	for id := uint(1); id <= 2000; id++ {
		p, other := c.Bind(id), c.Bind(id+10000)
		p.Add(11)
		other.Add(13)
		p.Release()
		other.Release()
		m := c.Drain()
		if m[id] != 11 || m[id+10000] != 13 || c.Len() != 0 {
			t.Fatal("final bytes/identity isolation", id, m)
		}
		total += m[id] + m[id+10000]
	}
	var nilProducer *Producer
	nilProducer.Add(3)
	nilProducer.Release()
	c.Bind(0).Add(3)
	if total != 48000 || c.Len() != 0 {
		t.Fatal(total, c.Len())
	}
}

func TestConcurrentCollectorsAndBoundTransientProducers(t *testing.T) {
	var c Counters
	p := c.Bind(9)
	var writers, collectors sync.WaitGroup
	done := make(chan struct{})
	sums := make(chan uint64, 3)
	for i := 0; i < 3; i++ {
		collectors.Add(1)
		go func() {
			defer collectors.Done()
			var total uint64
			for {
				for _, n := range c.Drain() {
					total += n
				}
				select {
				case <-done:
					sums <- total
					return
				default:
					runtime.Gosched()
				}
			}
		}()
	}
	for i := 0; i < 4; i++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for n := 0; n < 10000; n++ {
				p.Add(2)
				c.Add(9, 1)
			}
		}()
	}
	writers.Wait()
	p.Release()
	close(done)
	collectors.Wait()
	close(sums)
	var total uint64
	for n := range sums {
		total += n
	}
	for _, n := range c.Drain() {
		total += n
	}
	if total != 120000 || c.Len() != 0 {
		t.Fatal("concurrent collection mismatch", total, c.Len())
	}
}
