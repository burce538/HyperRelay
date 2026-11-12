package resource

import (
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLeaseRollbackAndReverseRelease(t *testing.T) {
	for fail := -1; fail < 3; fail++ {
		var order []int
		claims := make([]Reservation, 3)
		for i := range claims {
			i := i
			claims[i] = Reservation{Acquire: func() bool { return i != fail }, Release: func() { order = append(order, i) }}
		}
		l, denied := Acquire(claims...)
		if denied != fail {
			t.Fatal(denied, fail)
		}
		count := fail
		if fail < 0 {
			count = 3
			l.Release()
			l.Release()
		}
		want := make([]int, 0, count)
		for i := count - 1; i >= 0; i-- {
			want = append(want, i)
		}
		if len(order) != len(want) || len(want) > 0 && !reflect.DeepEqual(order, want) {
			t.Fatal(order, want)
		}
	}
}

func TestLeaseForksRetainOwnershipUntilAllWorkersExit(t *testing.T) {
	var used atomic.Int64
	l, _ := Acquire(Reservation{Acquire: func() bool { used.Add(1); return true }, Release: func() { used.Add(-1) }})
	held := l.Fork()
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		child := l.Fork()
		wg.Add(1)
		go func() { defer wg.Done(); child.Release(); child.Release() }()
	}
	l.Release()
	wg.Wait()
	if used.Load() != 1 || l.Fork() != nil {
		t.Fatal("released owner forked or live worker lost its budget")
	}
	held.Release()
	held.Release()
	if used.Load() != 0 {
		t.Fatal("reservation leaked")
	}
}

func TestLeaseConcurrentForkAndRelease(t *testing.T) {
	for round := 0; round < 100; round++ {
		var returned atomic.Int64
		l, _ := Acquire(Reservation{Acquire: func() bool { return true }, Release: func() { returned.Add(1) }})
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				child := l.Fork()
				if child != nil {
					child.Release()
				}
				l.Release()
			}()
		}
		wg.Wait()
		if returned.Load() != 1 {
			t.Fatal("duplicate/missing reservation return", returned.Load())
		}
	}
}
