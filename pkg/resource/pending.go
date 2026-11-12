package resource

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

const DefaultProcessPendingLimit int64 = 1024
const DefaultPeerPendingLimit int64 = 128
const DefaultRulePendingLimit int64 = 128

type pendingError struct{ kind string }

func (e *pendingError) Error() string { return "pending admission rejected: budget=" + e.kind }

var errProcessPending = &pendingError{"process_pending"}
var errPeerPending = &pendingError{"peer_pending"}
var errRulePending = &pendingError{"rule_pending"}
var errPendingEnded = errors.New("pending operation already ended or attempt in progress")

func IsPendingRejected(err error) bool { var e *pendingError; return errors.As(err, &e) }

type PendingStats struct {
	Used, Peak, RuleEntries, PeerEntries  int64
	ProcessDenied, RuleDenied, PeerDenied uint64
}
type PendingBudget struct {
	mu                                    sync.Mutex
	processLimit, peerLimit, ruleLimit    int64
	used, peak                            int64
	rules, peers                          map[string]int64
	processDenied, ruleDenied, peerDenied uint64
	started                               time.Time
	nextReport                            atomic.Int64
}

func NewPendingBudget(process, peer, rule int64) *PendingBudget {
	if process <= 0 || peer <= 0 || rule <= 0 {
		panic("pending limits must be positive")
	}
	return &PendingBudget{processLimit: process, peerLimit: peer, ruleLimit: rule, rules: make(map[string]int64), peers: make(map[string]int64), started: time.Now()}
}
func (b *PendingBudget) Stats() PendingStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return PendingStats{b.used, b.peak, int64(len(b.rules)), int64(len(b.peers)), b.processDenied, b.ruleDenied, b.peerDenied}
}
func (b *PendingBudget) takeRejectionReport(err error) bool {
	if !IsPendingRejected(err) {
		return false
	}
	now := time.Since(b.started).Nanoseconds()
	next := b.nextReport.Load()
	return now >= next && b.nextReport.CompareAndSwap(next, now+int64(30*time.Second))
}
func (b *PendingBudget) writeRejectionReport(err error) {
	s := b.Stats()
	logrus.Warnf("%s process_limit=%d peer_limit=%d rule_limit=%d in_use=%d", err, b.processLimit, b.peerLimit, b.ruleLimit, s.Used)
}
func (b *PendingBudget) ReportRejection(err error) {
	if b.takeRejectionReport(err) {
		b.writeRejectionReport(err)
	}
}

type pendingWarning struct {
	budget *PendingBudget
	err    error
}

var pendingWarnings = make(chan pendingWarning, 1)
var pendingWarningWorker sync.Once

// Managed receive loops cannot wait for an arbitrary log writer. One process
// worker and one queued best-effort warning bound diagnostic retention; quota
// rejection counters are already updated by admission and are never dropped.
func (b *PendingBudget) ReportRejectionAsync(err error) {
	if !b.takeRejectionReport(err) {
		return
	}
	pendingWarningWorker.Do(func() {
		go func() {
			for w := range pendingWarnings {
				w.budget.writeRejectionReport(w.err)
			}
		}()
	})
	select {
	case pendingWarnings <- pendingWarning{b, err}:
	default:
	}
}

// Pending holds one logical establishment, including target selection/retries.
// End only after acceptance or actual disposal of its result, never just on
// context cancellation. An active Attempt independently retains its reservation.
type Pending struct {
	mu                sync.Mutex
	budget            *PendingBudget
	rule, peer        string
	ended, attempting bool
	lease             *Lease
}

func (b *PendingBudget) Begin(rule uint) (*Pending, error) {
	k := strconv.FormatUint(uint64(rule), 10)
	b.mu.Lock()
	if b.used >= b.processLimit {
		b.processDenied++
		b.mu.Unlock()
		return nil, errProcessPending
	}
	if b.rules[k] >= b.ruleLimit {
		b.ruleDenied++
		b.mu.Unlock()
		return nil, errRulePending
	}
	b.used++
	b.rules[k]++
	if b.used > b.peak {
		b.peak = b.used
	}
	b.mu.Unlock()
	p := &Pending{budget: b, rule: k}
	p.lease, _ = Acquire(Reservation{Acquire: func() bool { return true }, Release: func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		b.mu.Lock()
		defer b.mu.Unlock()
		if p.peer != "" {
			b.peers[p.peer]--
			if b.peers[p.peer] == 0 {
				delete(b.peers, p.peer)
			}
			p.peer = ""
		}
		b.rules[p.rule]--
		if b.rules[p.rule] == 0 {
			delete(b.rules, p.rule)
		}
		b.used--
	}})
	return p, nil
}
func (p *Pending) End() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.ended {
		p.mu.Unlock()
		return
	}
	p.ended = true
	p.mu.Unlock()
	p.lease.Release()
}
func (p *Pending) clearPeer() {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	if p.peer != "" {
		b.peers[p.peer]--
		if b.peers[p.peer] == 0 {
			delete(b.peers, p.peer)
		}
		p.peer = ""
	}
}

func (p *Pending) Attempt(peer string, dial func() (net.Conn, error)) (net.Conn, error) {
	if peer == "" {
		return nil, errors.New("empty pending peer key")
	}
	p.mu.Lock()
	if p.ended || p.attempting || p.peer != "" {
		p.mu.Unlock()
		return nil, errPendingEnded
	}
	b := p.budget
	b.mu.Lock()
	if b.peers[peer] >= b.peerLimit {
		b.peerDenied++
		b.mu.Unlock()
		p.mu.Unlock()
		return nil, errPeerPending
	}
	b.peers[peer]++
	p.peer = peer
	b.mu.Unlock()
	work := p.lease.Fork()
	p.attempting = true
	p.mu.Unlock()
	defer work.Release()
	defer func() { p.mu.Lock(); p.attempting = false; p.mu.Unlock() }()
	conn, err := dial()
	p.mu.Lock()
	ended := p.ended
	p.mu.Unlock()
	if err != nil || conn == nil || ended {
		if conn != nil {
			_ = conn.Close()
		} // The slot remains held across a slow late Close.
		p.clearPeer()
		if err == nil {
			err = net.ErrClosed
		}
		return nil, err
	}
	return conn, nil
}

type pendingContext struct {
	operation *Pending
	peer      string
}
type pendingContextKey struct{}

func WithPending(ctx context.Context, p *Pending, peer string) context.Context {
	return context.WithValue(ctx, pendingContextKey{}, pendingContext{p, peer})
}
func PendingDial(ctx context.Context, addr string, dial func() (net.Conn, error)) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	checked := func() (net.Conn, error) {
		conn, err := dial()
		if err == nil {
			err = ctx.Err()
		}
		return conn, err
	}
	if v, ok := ctx.Value(pendingContextKey{}).(pendingContext); ok && v.operation != nil {
		peer := v.peer
		if peer == "" {
			peer = EndpointPendingPeer("target", addr)
		}
		return v.operation.Attempt(peer, checked)
	}
	conn, err := checked()
	if err != nil && conn != nil {
		_ = conn.Close()
		conn = nil
	}
	if conn == nil && err == nil {
		err = net.ErrClosed
	}
	return conn, err
}
func EndpointPendingPeer(kind, addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return kind + ":" + strings.ToLower(strings.TrimSpace(addr))
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else {
		host = strings.ToLower(host)
	}
	if n, e := strconv.Atoi(port); e == nil {
		port = strconv.Itoa(n)
	}
	return kind + ":" + net.JoinHostPort(host, port)
}

type pendingSource struct {
	mu      sync.Mutex
	budget  *PendingBudget
	started bool
}

func (s *pendingSource) get() *PendingBudget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return s.budget
}
func (s *pendingSource) configure(process, peer int64) error {
	if process <= 0 || peer <= 0 {
		return errors.New("pending limits must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("process pending budget already in use; restart required")
	}
	s.budget = NewPendingBudget(process, peer, DefaultRulePendingLimit)
	return nil
}

var defaultPending = pendingSource{budget: NewPendingBudget(DefaultProcessPendingLimit, DefaultPeerPendingLimit, DefaultRulePendingLimit)}

func ProcessPending() *PendingBudget { return defaultPending.get() }
func ConfigureProcessPending(process, peer int64) error {
	return defaultPending.configure(process, peer)
}
func ParsePendingLimit(raw, name string) (int64, error) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return n, nil
}
