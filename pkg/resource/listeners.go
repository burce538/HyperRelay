package resource

import (
	"errors"
	"strconv"
	"sync"
)

const DefaultListenerLimit int64 = 1024

func NewListenerBudget(limit int64) *WorkBudget { return newWorkBudget("forwarding_listeners", limit) }

var ErrListenerCapacity = errors.New("forwarding listener admission rejected: budget=forwarding_listeners")

type listenerSource struct {
	mu      sync.Mutex
	budget  *WorkBudget
	started bool
}

func (s *listenerSource) get() *WorkBudget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return s.budget
}
func (s *listenerSource) configure(limit int64) error {
	if limit <= 0 {
		return errors.New("listener limit must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("listener budget already in use; restart required")
	}
	s.budget = newWorkBudget("forwarding_listeners", limit)
	return nil
}

var defaultListeners = listenerSource{budget: newWorkBudget("forwarding_listeners", DefaultListenerLimit)}

func ProcessListeners() *WorkBudget        { return defaultListeners.get() }
func ConfigureListeners(limit int64) error { return defaultListeners.configure(limit) }
func ParseListenerLimit(raw string) (int64, error) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New("listener-limit must be a positive integer")
	}
	return n, nil
}
func AcquireListener() (*Lease, error) {
	b := ProcessListeners()
	l, denied := Acquire(Reservation{Acquire: b.TryAcquire, Release: b.Release})
	if denied >= 0 {
		b.ReportRejection()
		return nil, ErrListenerCapacity
	}
	return l, nil
}
