package resource

import (
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

// This bounds admitted TCP forwarding/authorized-target work, not every socket
// or byte in the process. It is not a tested concurrent-throughput guarantee.
const DefaultTCPWorkLimit int64 = 16384

var ErrTCPWorkCapacity = errors.New("process TCP work capacity exhausted")

// WorkBudget is an immutable named counter; protocol-specific constructors
// provide independent scopes while sharing the same atomic ownership logic.
type WorkBudget struct {
	kind       string
	limit      int64
	used, peak atomic.Int64
	denied     atomic.Uint64
	started    time.Time
	nextReport atomic.Int64
}
type TCPWorkBudget = WorkBudget

func NewTCPWorkBudget(limit int64) *TCPWorkBudget {
	return newWorkBudget("process_tcp", limit)
}
func newWorkBudget(kind string, limit int64) *WorkBudget {
	if limit <= 0 {
		panic("work limit must be positive")
	}
	return &WorkBudget{kind: kind, limit: limit, started: time.Now()}
}
func (b *TCPWorkBudget) TryAcquire() bool {
	for old := b.used.Load(); ; old = b.used.Load() {
		if old >= b.limit {
			b.denied.Add(1)
			return false
		}
		if b.used.CompareAndSwap(old, old+1) {
			for p := b.peak.Load(); old+1 > p && !b.peak.CompareAndSwap(p, old+1); p = b.peak.Load() {
			}
			return true
		}
	}
}
func (b *TCPWorkBudget) Release() {
	if b.used.Add(-1) < 0 {
		panic("negative work budget")
	}
}
func (b *TCPWorkBudget) Used() int64    { return b.used.Load() }
func (b *TCPWorkBudget) Limit() int64   { return b.limit }
func (b *TCPWorkBudget) Peak() int64    { return b.peak.Load() }
func (b *TCPWorkBudget) Denied() uint64 { return b.denied.Load() }

// Call after releasing component locks. Report at most once per thirty seconds
// using monotonic elapsed time; rejected sockets/targets never enter a waiter
// queue, and a rejection storm cannot create one log line per connection.
func (b *TCPWorkBudget) ReportRejection() {
	now := time.Since(b.started).Nanoseconds()
	next := b.nextReport.Load()
	if now < next || !b.nextReport.CompareAndSwap(next, now+int64(30*time.Second)) {
		return
	}
	logrus.Warnf("Work admission rejected: budget=%s limit=%d in_use=%d denied=%d", b.kind, b.limit, b.Used(), b.Denied())
}

type tcpBudgetSource struct {
	mu      sync.Mutex
	budget  *TCPWorkBudget
	started bool
}

func (s *tcpBudgetSource) get() *TCPWorkBudget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return s.budget
}
func (s *tcpBudgetSource) configure(limit int64) error {
	if limit <= 0 {
		return errors.New("process TCP work limit must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("process TCP budget already in use; restart required")
	}
	s.budget = NewTCPWorkBudget(limit)
	return nil
}

var processTCP = tcpBudgetSource{budget: NewTCPWorkBudget(DefaultTCPWorkLimit)}

func ProcessTCP() *TCPWorkBudget { return processTCP.get() }

// ConfigureProcessTCP is startup-only. No live counter can be replaced/reset
// while old forwarding work still owns its reservations.
func ConfigureProcessTCP(limit int64) error { return processTCP.configure(limit) }
func ParseTCPWorkLimit(raw string) (int64, error) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New("process-tcp-limit must be a positive integer")
	}
	return n, nil
}
