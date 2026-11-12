// Package resource carries budget ownership across component boundaries.
package resource

import (
	"sync"
	"sync/atomic"
)

// Reservation callbacks account resources only; they must not do network I/O.
// Callers retain their existing budget values and admission ordering.
type Reservation struct {
	Acquire func() bool
	Release func()
}

type leaseState struct {
	refs   atomic.Int64
	claims []Reservation
}

// Lease is one handle to a shared reservation. Use Fork for another worker;
// copying the pointer transfers the same handle and does not create ownership.
// Do not copy the struct. Release is idempotent for each handle.
type Lease struct {
	mu       sync.Mutex
	state    *leaseState
	released bool
}

// Acquire rolls back a partial acquisition in reverse order. The second return
// value is -1 on success or the denied reservation's index, without an error
// allocation on an overload path.
func Acquire(claims ...Reservation) (*Lease, int) {
	for _, c := range claims {
		if c.Acquire == nil || c.Release == nil {
			panic("invalid resource reservation")
		}
	}
	for i, c := range claims {
		if !c.Acquire() {
			for j := i - 1; j >= 0; j-- {
				claims[j].Release()
			}
			return nil, i
		}
	}
	s := &leaseState{claims: append([]Reservation(nil), claims...)}
	s.refs.Store(1)
	return &Lease{state: s}, -1
}

func (l *Lease) Fork() *Lease {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}
	l.state.refs.Add(1)
	return &Lease{state: l.state}
}

// Release returns budgets only after every worker/close handle is released.
// A stop request or removal from a lookup index is not a release condition.
func (l *Lease) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return
	}
	l.released = true
	s := l.state
	l.state = nil
	l.mu.Unlock()
	if s.refs.Add(-1) == 0 {
		for i := len(s.claims) - 1; i >= 0; i-- {
			s.claims[i].Release()
		}
		s.claims = nil
	}
}
