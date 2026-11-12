package resource

import (
	"errors"
	"strconv"
	"sync"
)

const DefaultAuthorizedUDPLimit int64 = 4096

var ErrAuthorizedUDPCapacity = errors.New("authorized UDP work capacity exhausted")

func NewAuthorizedUDPBudget(limit int64) *WorkBudget { return newWorkBudget("authorized_udp", limit) }

type authorizedUDPSource struct {
	mu      sync.Mutex
	budget  *WorkBudget
	started bool
}

func (s *authorizedUDPSource) get() *WorkBudget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return s.budget
}
func (s *authorizedUDPSource) configure(limit int64) error {
	if limit <= 0 {
		return errors.New("authorized UDP limit must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("authorized UDP budget already in use; restart required")
	}
	s.budget = NewAuthorizedUDPBudget(limit)
	return nil
}

var authorizedUDP = authorizedUDPSource{budget: NewAuthorizedUDPBudget(DefaultAuthorizedUDPLimit)}

func ProcessAuthorizedUDP() *WorkBudget        { return authorizedUDP.get() }
func ConfigureAuthorizedUDP(limit int64) error { return authorizedUDP.configure(limit) }
func ParseAuthorizedUDPLimit(raw string) (int64, error) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New("authorized-udp-limit must be a positive integer")
	}
	return n, nil
}
