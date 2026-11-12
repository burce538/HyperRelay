package resource

import (
	"sync"
	"testing"
)

func TestTCPWorkBudgetConcurrentBoundAndReturn(t *testing.T) {
	b := NewTCPWorkBudget(4)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 1000; n++ {
				if b.TryAcquire() {
					if b.Used() > b.Limit() {
						t.Error("capacity exceeded")
					}
					b.Release()
				}
			}
		}()
	}
	wg.Wait()
	if b.Used() != 0 || b.Peak() > 4 {
		t.Fatal("work budget leaked or overshot")
	}
	for i := 0; i < 4; i++ {
		if !b.TryAcquire() {
			t.Fatal("available capacity lost")
		}
	}
	if b.TryAcquire() || b.Denied() == 0 {
		t.Fatal("full budget admitted work")
	}
	for i := 0; i < 4; i++ {
		b.Release()
	}
}

func TestTCPWorkBudgetConfigurationFreezesBeforeUse(t *testing.T) {
	s := tcpBudgetSource{budget: NewTCPWorkBudget(10)}
	if e := s.configure(2); e != nil {
		t.Fatal(e)
	}
	b := s.get()
	if !b.TryAcquire() {
		t.Fatal("capacity unavailable")
	}
	if e := s.configure(100); e == nil || s.get() != b || b.Used() != 1 {
		t.Fatal("configuration erased a live counter")
	}
	b.Release()
	if e := s.configure(100); e == nil {
		t.Fatal("live process silently replaced its budget after becoming idle")
	}
}

func TestTCPWorkBudgetConfigurationValues(t *testing.T) {
	for raw, valid := range map[string]bool{"16384": true, "1": true, "0": false, "-1": false, "bad": false, "9223372036854775808": false} {
		_, e := ParseTCPWorkLimit(raw)
		if (e == nil) != valid {
			t.Fatal(raw, e)
		}
	}
}
