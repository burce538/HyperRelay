package resource

import (
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

const DefaultInboundTransportLimit int64 = 1024
const DefaultInboundAuthLimit int64 = 1024
const DefaultConnectionAuthLimit int64 = 128

type inboundError string

func (e inboundError) Error() string { return "inbound admission rejected: budget=" + string(e) }

var ErrInboundTransport error = inboundError("inbound_transport")
var ErrInboundAuth error = inboundError("inbound_auth")
var ErrConnectionAuth error = inboundError("connection_auth")

type InboundStats struct {
	Transports, Authorizing, PeakTransports, PeakAuthorizing int64
	TransportDenied, AuthDenied, ConnectionDenied            uint64
}

// InboundBudget limits accepted transport owners and establishment handlers.
// Transport owners persist through real Close and retained handler references;
// they are not just a count of sockets currently visible in an accept registry.
type InboundBudget struct {
	mu                                                       sync.Mutex
	transportLimit, authLimit, connectionAuthLimit           int64
	transports, authorizing, peakTransports, peakAuthorizing int64
	transportDenied, authDenied, connectionDenied            uint64
	started                                                  time.Time
	nextReport                                               atomic.Int64
}

func NewInboundBudget(transports, auth, perConnection int64) *InboundBudget {
	if transports <= 0 || auth <= 0 || perConnection <= 0 {
		panic("inbound limits must be positive")
	}
	return &InboundBudget{transportLimit: transports, authLimit: auth, connectionAuthLimit: perConnection, started: time.Now()}
}
func (b *InboundBudget) Stats() InboundStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return InboundStats{b.transports, b.authorizing, b.peakTransports, b.peakAuthorizing, b.transportDenied, b.authDenied, b.connectionDenied}
}
func (b *InboundBudget) TransportLimit() int64 { return b.transportLimit }
func (b *InboundBudget) ReportRejection(err error) {
	var kind inboundError
	if !errors.As(err, &kind) {
		return
	}
	now := time.Since(b.started).Nanoseconds()
	next := b.nextReport.Load()
	if now < next || !b.nextReport.CompareAndSwap(next, now+int64(30*time.Second)) {
		return
	}
	s := b.Stats()
	logrus.Warnf("%s transport_limit=%d auth_limit=%d connection_auth_limit=%d transports=%d authorizing=%d", err, b.transportLimit, b.authLimit, b.connectionAuthLimit, s.Transports, s.Authorizing)
}

type InboundTransport struct {
	budget      *InboundBudget
	closing     bool
	authorizing int64
	lease       *Lease
} // mutable fields under budget.mu
func (b *InboundBudget) BeginTransport() (*InboundTransport, error) {
	b.mu.Lock()
	if b.transports >= b.transportLimit {
		b.transportDenied++
		b.mu.Unlock()
		return nil, ErrInboundTransport
	}
	b.transports++
	if b.transports > b.peakTransports {
		b.peakTransports = b.transports
	}
	b.mu.Unlock()
	t := &InboundTransport{budget: b}
	t.lease, _ = Acquire(Reservation{Acquire: func() bool { return true }, Release: func() { b.mu.Lock(); b.transports--; b.mu.Unlock() }})
	return t, nil
}

// Release follows actual transport Close, not a cancellation request. Accepted
// handlers keep references until their own cleanup returns.
func (t *InboundTransport) Release() {
	if t == nil {
		return
	}
	t.budget.mu.Lock()
	t.closing = true
	t.budget.mu.Unlock()
	t.lease.Release()
}
func (t *InboundTransport) Retain() *Lease {
	t.budget.mu.Lock()
	defer t.budget.mu.Unlock()
	if t.closing {
		return nil
	}
	return t.lease.Fork()
}

type InboundAuthorization struct {
	transport               *InboundTransport
	work                    *Lease
	finishOnce, releaseOnce sync.Once
	accepted                atomic.Bool
}

func (t *InboundTransport) BeginAuthorize() (*InboundAuthorization, error) {
	b := t.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	if t.closing {
		return nil, net.ErrClosed
	}
	if b.authorizing >= b.authLimit {
		b.authDenied++
		return nil, ErrInboundAuth
	}
	if t.authorizing >= b.connectionAuthLimit {
		b.connectionDenied++
		return nil, ErrConnectionAuth
	}
	b.authorizing++
	t.authorizing++
	if b.authorizing > b.peakAuthorizing {
		b.peakAuthorizing = b.authorizing
	}
	return &InboundAuthorization{transport: t, work: t.lease.Fork()}, nil
}
func (a *InboundAuthorization) finish() {
	a.finishOnce.Do(func() {
		b := a.transport.budget
		b.mu.Lock()
		b.authorizing--
		a.transport.authorizing--
		b.mu.Unlock()
	})
}

// Accept follows successful target admission and the establishment reply. It
// releases the authorizing slot; the handler still retains its transport owner.
func (a *InboundAuthorization) Accept()                 { a.accepted.Store(true); a.finish() }
func (a *InboundAuthorization) Accepted() bool          { return a.accepted.Load() }
func (a *InboundAuthorization) RetainTransport() *Lease { return a.work.Fork() }
func (a *InboundAuthorization) Release() {
	if a == nil {
		return
	}
	a.releaseOnce.Do(func() { a.finish(); a.work.Release() })
}

type inboundSource struct {
	mu      sync.Mutex
	budget  *InboundBudget
	started bool
}

func (s *inboundSource) get() *InboundBudget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return s.budget
}
func (s *inboundSource) configure(transports, auth int64) error {
	if transports <= 0 || auth <= 0 {
		return errors.New("inbound limits must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("inbound budget already in use; restart required")
	}
	s.budget = NewInboundBudget(transports, auth, DefaultConnectionAuthLimit)
	return nil
}

var defaultInbound = inboundSource{budget: NewInboundBudget(DefaultInboundTransportLimit, DefaultInboundAuthLimit, DefaultConnectionAuthLimit)}

func ProcessInbound() *InboundBudget { return defaultInbound.get() }
func ConfigureProcessInbound(transports, auth int64) error {
	return defaultInbound.configure(transports, auth)
}
func ParseInboundLimit(raw, name string) (int64, error) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New(name + " must be a positive integer")
	}
	return n, nil
}
