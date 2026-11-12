package resource

import (
	"errors"
	"github.com/sirupsen/logrus"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const DefaultOutboundSlots int64 = 1024
const DefaultPeerOutboundSlots int64 = 64
const MaxOutboundPoolSlots = 16

var ErrOutboundSlots = errors.New("outbound admission rejected: budget=outbound_slots")
var ErrPeerOutboundSlots = errors.New("outbound admission rejected: budget=peer_outbound_slots")
var ErrOutboundPoolSize = errors.New("outbound pool size must be from 1 to 16")

type OutboundStats struct {
	Reserved, Peak, PeerEntries int64
	ProcessDenied, PeerDenied   uint64
}
type OutboundBudget struct {
	mu                           sync.Mutex
	limit, peerLimit, used, peak int64
	peers                        map[string]int64
	processDenied, peerDenied    uint64
	started                      time.Time
	nextReport                   atomic.Int64
}

func NewOutboundBudget(limit, peerLimit int64) *OutboundBudget {
	if limit <= 0 || peerLimit <= 0 {
		panic("outbound limits must be positive")
	}
	return &OutboundBudget{limit: limit, peerLimit: peerLimit, peers: make(map[string]int64), started: time.Now()}
}
func (b *OutboundBudget) Stats() OutboundStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return OutboundStats{b.used, b.peak, int64(len(b.peers)), b.processDenied, b.peerDenied}
}

// Reserve charges configured pool slots, even when cold/empty. Slot replacement
// is serialized, and the reservation survives late dial/open/Close cleanup.
func (b *OutboundBudget) Reserve(peer string, slots int) (*Lease, error) {
	if slots < 1 || slots > MaxOutboundPoolSlots {
		return nil, ErrOutboundPoolSize
	}
	if peer == "" {
		return nil, errors.New("empty outbound endpoint")
	}
	n := int64(slots)
	b.mu.Lock()
	if n > b.limit-b.used {
		b.processDenied++
		b.mu.Unlock()
		return nil, ErrOutboundSlots
	}
	if n > b.peerLimit-b.peers[peer] {
		b.peerDenied++
		b.mu.Unlock()
		return nil, ErrPeerOutboundSlots
	}
	b.used += n
	b.peers[peer] += n
	if b.used > b.peak {
		b.peak = b.used
	}
	b.mu.Unlock()
	l, _ := Acquire(Reservation{Acquire: func() bool { return true }, Release: func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.used -= n
		b.peers[peer] -= n
		if b.peers[peer] == 0 {
			delete(b.peers, peer)
		}
	}})
	return l, nil
}
func (b *OutboundBudget) ReportRejection(err error) {
	if !errors.Is(err, ErrOutboundSlots) && !errors.Is(err, ErrPeerOutboundSlots) {
		return
	}
	now := time.Since(b.started).Nanoseconds()
	next := b.nextReport.Load()
	if now < next || !b.nextReport.CompareAndSwap(next, now+int64(30*time.Second)) {
		return
	}
	s := b.Stats()
	logrus.Warnf("%s limit=%d peer_limit=%d reserved=%d", err, b.limit, b.peerLimit, s.Reserved)
}

type outboundSource struct {
	mu      sync.Mutex
	budget  *OutboundBudget
	started bool
}

func (s *outboundSource) get() *OutboundBudget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return s.budget
}
func (s *outboundSource) configure(limit, peer int64) error {
	if limit <= 0 || peer <= 0 {
		return errors.New("outbound limits must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("outbound budget already in use; restart required")
	}
	s.budget = NewOutboundBudget(limit, peer)
	return nil
}

var defaultOutbound = outboundSource{budget: NewOutboundBudget(DefaultOutboundSlots, DefaultPeerOutboundSlots)}

func ProcessOutbound() *OutboundBudget          { return defaultOutbound.get() }
func ConfigureOutbound(limit, peer int64) error { return defaultOutbound.configure(limit, peer) }
func ParseOutboundLimit(raw, name string) (int64, error) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New(name + " must be a positive integer")
	}
	return n, nil
}
