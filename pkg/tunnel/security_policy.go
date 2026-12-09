package tunnel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hyperrelay/pkg/lifecycle"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
	"net"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type securityGrant struct {
	leaseUntil  int64
	pending     bool
	definition  protocol.TunnelGrant
	targets     map[string]bool
	fingerprint string
}
type securityDial struct {
	key, address, network, fingerprint string
	revoked                            bool // ServerSecurity.mu
}
type ServerSecurity struct {
	Identity       *Identity
	AllowPlaintext bool
	DialRelay      func(string, string) (net.Conn, error)
	mu             sync.Mutex
	grants         map[string]securityGrant
	peers          map[string]bool
	status         protocol.TunnelStatus
	connected      bool
	closed         bool
	active         map[*authorizedConn]string
	stop           chan struct{}
	once           sync.Once
	wake           chan struct{}
	done           chan struct{}
	cleanup        *lifecycle.CloseQueue
	retiring       int
	pending        map[*securityDial]struct{}
	retiringDials  int
	tcpBudget      *resource.TCPWorkBudget
	udpBudget      *resource.WorkBudget
	pendingBudget  *resource.PendingBudget
}

func NewServerSecurity(identity *Identity, tcpBudgets ...*resource.TCPWorkBudget) *ServerSecurity {
	s := &ServerSecurity{Identity: identity, grants: make(map[string]securityGrant), active: make(map[*authorizedConn]string), stop: make(chan struct{})}
	s.pending = make(map[*securityDial]struct{})
	s.pendingBudget = resource.ProcessPending()
	s.udpBudget = resource.ProcessAuthorizedUDP()
	if len(tcpBudgets) > 1 {
		panic("at most one TCP work budget")
	}
	if len(tcpBudgets) == 1 {
		s.tcpBudget = tcpBudgets[0]
		if s.tcpBudget == nil {
			panic("nil TCP work budget")
		}
	} else {
		s.tcpBudget = resource.ProcessTCP()
	}
	s.wake, s.done = make(chan struct{}, 1), make(chan struct{})
	s.cleanup = lifecycle.NewCloseQueue(8, 16, s.notifyCleanup)
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.wake:
			case <-ticker.C:
			}
			s.expire()
			s.mu.Lock()
			finished := s.closed && len(s.active) == 0 && len(s.pending) == 0
			s.mu.Unlock()
			if finished {
				s.cleanup.Wait()
				return
			}
		}
	}()
	return s
}
func grantKey(peer string, scope uint) string {
	return peer + ":" + strconv.FormatUint(uint64(scope), 10)
}
func policyFingerprint(grants []protocol.TunnelGrant) string {
	data, _ := json.Marshal(grants)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
func (s *ServerSecurity) Apply(policy protocol.TunnelPolicy) protocol.TunnelStatus {
	if policy.Pending {
		s.Disconnected()
		return s.Status()
	}
	grants := append([]protocol.TunnelGrant(nil), policy.Grants...)
	sort.Slice(grants, func(i, j int) bool {
		return grantKey(grants[i].Peer, grants[i].Scope) < grantKey(grants[j].Peer, grants[j].Scope)
	})
	entries := make(map[string]securityGrant)
	failure := ""
	if policy.LeaseUntil <= time.Now().Unix() || policy.LeaseUntil > time.Now().Add(2*time.Minute).Unix() {
		failure = "invalid tunnel policy lease"
	}
	for _, g := range grants {
		_, e := ParsePublicKey(g.Peer)
		if e != nil || g.Scope == 0 || (g.Protocol != "tcp" && g.Protocol != "udp" && g.Protocol != "all") || len(g.Targets) == 0 {
			failure = "invalid tunnel grant"
			break
		}
		key := grantKey(g.Peer, g.Scope)
		if _, duplicate := entries[key]; duplicate {
			failure = "duplicate tunnel grant"
			break
		}
		targets := make(map[string]bool)
		for _, target := range g.Targets {
			address, e := canonicalTarget(target)
			if e != nil {
				failure = "invalid tunnel target"
				break
			}
			targets[address] = true
		}
		g.Targets = append([]string(nil), g.Targets...)
		sort.Strings(g.Targets)
		entries[key] = securityGrant{definition: g, targets: targets, fingerprint: policyFingerprint([]protocol.TunnelGrant{g}), leaseUntil: policy.LeaseUntil}
	}
	if failure != "" {
		entries = make(map[string]securityGrant)
	}
	pendingByScope := make(map[uint][]protocol.TunnelGrant)
	for _, pending := range policy.PendingGrants {
		pendingByScope[pending.Scope] = append(pendingByScope[pending.Scope], pending)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return s.Status()
	}
	if failure == "" {
		for key, old := range s.grants {
			for _, pending := range pendingByScope[old.definition.Scope] {
				if sameGrantShape(old.definition, pending) {
					old.pending = true
					if _, fresh := entries[key]; !fresh {
						entries[key] = old
					}
				}
			}
		}
	}
	peers := make(map[string]bool, len(entries))
	for _, entry := range entries {
		peers[entry.definition.Peer] = true
	}
	s.grants = entries
	s.peers = peers
	s.status = protocol.TunnelStatus{Fingerprint: policyFingerprint(grants), LeaseUntil: policy.LeaseUntil, Error: failure}
	s.connected = failure == ""
	s.mu.Unlock()
	s.expire()
	return s.Status()
}

func (s *ServerSecurity) AllowsPeer(peer string) bool {
	if s == nil || peer == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connected && !s.closed && s.peers[peer]
}
func (s *ServerSecurity) Status() protocol.TunnelStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	copy := s.status
	copy.GrantCount = len(s.grants)
	for _, grant := range s.grants {
		if grant.pending {
			copy.PendingGrants++
		}
	}
	copy.ActiveTargets = len(s.active)
	copy.Ready = s.connected && copy.Error == "" && copy.LeaseUntil > time.Now().Unix()
	return copy
}
func (s *ServerSecurity) Disconnected() { s.mu.Lock(); s.connected = false; s.mu.Unlock() }
func (s *ServerSecurity) validLocked(key, address, network string, now int64) (securityGrant, bool) {
	g, ok := s.grants[key]
	return g, ok && s.status.Error == "" && s.status.LeaseUntil > now && g.leaseUntil > now && (g.definition.ExpiresAt == 0 || g.definition.ExpiresAt > now) && g.targets[address] && (g.definition.Protocol == network || g.definition.Protocol == "all")
}
func (s *ServerSecurity) Dial(request authorizedRequest, dial func(string, string) (net.Conn, error)) (net.Conn, error) {
	key := grantKey(request.peer, request.scope)
	address, e := canonicalTarget(net.JoinHostPort(request.host, strconv.Itoa(request.port)))
	if e != nil {
		return nil, e
	}
	network := "tcp"
	if request.mode != 0 {
		network = "udp"
	}
	s.mu.Lock()
	grant, ok := s.validLocked(key, address, network, time.Now().Unix())
	ok = ok && s.connected && !grant.pending && s.retiring+s.retiringDials < 16
	var preparing *securityDial
	var admission *resource.Lease
	var operation *resource.Pending
	if ok {
		budget, capacityErr := s.tcpBudget, resource.ErrTCPWorkCapacity
		if network == "udp" {
			budget, capacityErr = s.udpBudget, resource.ErrAuthorizedUDPCapacity
		}
		var denied int
		admission, denied = resource.Acquire(resource.Reservation{Acquire: budget.TryAcquire, Release: budget.Release})
		if denied >= 0 {
			s.mu.Unlock()
			budget.ReportRejection()
			return nil, capacityErr
		}
	}
	if ok {
		operation, e = s.pendingBudget.Begin(request.scope)
		if e != nil {
			admission.Release()
			s.mu.Unlock()
			s.pendingBudget.ReportRejection(e)
			return nil, e
		}
		preparing = &securityDial{key: key, address: address, network: network, fingerprint: grant.fingerprint}
		s.pending[preparing] = struct{}{}
	}
	s.mu.Unlock()
	if !ok {
		return nil, ErrTunnelAuthorization
	}
	if grant.definition.Relay {
		dial = func(network, address string) (net.Conn, error) {
			if s.DialRelay == nil {
				return nil, ErrTunnelAuthorization
			}
			return s.DialRelay(network, address)
		}
	}
	conn, e := operation.Attempt("authenticated:"+request.peer, func() (net.Conn, error) { return dial(network, address) })
	owned := &authorizedConn{Conn: conn, security: s, key: key, address: address, network: network, fingerprint: grant.fingerprint, admission: admission, pendingOperation: operation}
	if admission != nil {
		owned.work.Store(1)
	}
	s.mu.Lock()
	delete(s.pending, preparing)
	if preparing.revoked {
		s.retiringDials--
	}
	if conn == nil {
		operation.End()
		admission.Release()
		s.mu.Unlock()
		s.notifyCleanup()
		if e == nil {
			e = net.ErrClosed
		}
		return nil, e
	}
	current, valid := s.validLocked(key, address, network, time.Now().Unix())
	valid = valid && !preparing.revoked && e == nil && s.connected && !current.pending && current.fingerprint == grant.fingerprint && s.retiring+s.retiringDials < 16
	if valid {
		owned.pendingOperation = nil
		s.active[owned] = key
	} else {
		s.active[owned] = key
		owned.revoked.Store(true)
		s.retiring++
	}
	s.mu.Unlock()
	if !valid {
		s.expire()
		s.notifyCleanup()
		if e != nil {
			return nil, e
		}
		return nil, ErrTunnelAuthorization
	}
	operation.End()
	return owned, nil
}

func sameGrantShape(current, pending protocol.TunnelGrant) bool {
	if current.Scope != pending.Scope || current.Protocol != pending.Protocol || current.ExpiresAt != pending.ExpiresAt || current.Relay != pending.Relay || len(current.Targets) != len(pending.Targets) {
		return false
	}
	left := make([]string, 0, len(current.Targets))
	right := make([]string, 0, len(pending.Targets))
	for _, target := range current.Targets {
		address, e := canonicalTarget(target)
		if e != nil {
			return false
		}
		left = append(left, address)
	}
	for _, target := range pending.Targets {
		address, e := canonicalTarget(target)
		if e != nil {
			return false
		}
		right = append(right, address)
	}
	sort.Strings(left)
	sort.Strings(right)
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
func (s *ServerSecurity) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for d := range s.pending {
		grant, valid := s.validLocked(d.key, d.address, d.network, time.Now().Unix())
		if !d.revoked && (!valid || grant.fingerprint != d.fingerprint) {
			d.revoked = true
			s.retiringDials++
		}
	}
	for conn, key := range s.active {
		grant, valid := s.validLocked(key, conn.address, conn.network, time.Now().Unix())
		if !valid || grant.fingerprint != conn.fingerprint {
			if !conn.revoked.Swap(true) {
				s.retiring++
			}
		}
		if conn.revoked.Load() && !conn.queued {
			owned := conn
			if s.cleanup.TrySubmit(func() { owned.Close() }) {
				conn.queued = true
			}
		}
	}
}
func (s *ServerSecurity) notifyCleanup() {
	// Normal connection churn must not turn the one-second lease sweep into
	// a full active-map scan on every open/close. Wake only an owner with real
	// cleanup pressure, or a shutdown waiting for its in-flight operations.
	s.mu.Lock()
	needed := s.closed || s.retiring+s.retiringDials > 0
	s.mu.Unlock()
	if !needed {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *ServerSecurity) ReclaimPending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retiring + s.retiringDials
}

func (s *ServerSecurity) TryReclaimPending() (int, bool) {
	if !s.mu.TryLock() {
		return 0, false
	}
	defer s.mu.Unlock()
	return s.retiring + s.retiringDials, true
}
func (s *ServerSecurity) Close() {
	s.once.Do(func() {
		close(s.stop)
		s.mu.Lock()
		s.status.LeaseUntil = 0
		s.connected = false
		s.closed = true
		s.mu.Unlock()
		s.expire()
		s.notifyCleanup()
	})
	<-s.done
}

type authorizedConn struct {
	net.Conn
	security                           *ServerSecurity
	key, address, network, fingerprint string
	once                               sync.Once
	revoked                            atomic.Bool
	queued                             bool // security.mu
	admission                          *resource.Lease
	pendingOperation                   *resource.Pending // rejected late dial remains charged until actual Close
	work                               atomic.Int64      // close owner + active I/O; no allocation per Read/Write
}

func (c *authorizedConn) Close() error {
	var e error
	c.once.Do(func() {
		defer c.endIO()
		defer c.pendingOperation.End()
		// Keep the resource visible until the actual Close returns, even when
		// the caller is a stream worker rather than the cleanup pool.
		c.security.mu.Lock()
		if !c.revoked.Swap(true) {
			c.security.retiring++
		}
		c.security.mu.Unlock()
		e = c.Conn.Close()
		c.security.mu.Lock()
		delete(c.security.active, c)
		c.security.retiring--
		c.security.mu.Unlock()
		c.security.notifyCleanup()
	})
	return e
}
func (c *authorizedConn) Read(b []byte) (int, error) {
	if !c.beginIO() {
		return 0, ErrTunnelAuthorization
	}
	defer c.endIO()
	return c.Conn.Read(b)
}
func (c *authorizedConn) BorrowIO() (net.Conn, func(), error) {
	if !c.beginIO() {
		return nil, nil, ErrTunnelAuthorization
	}
	conn, release, err := relay.BorrowIO(c.Conn)
	if err != nil {
		c.endIO()
		return nil, nil, err
	}
	view := &relay.WorkerIO{Conn: conn, Owner: c, Check: func() error {
		if c.revoked.Load() {
			return ErrTunnelAuthorization
		}
		return nil
	}}
	return view, relay.ReleaseIO(release, c.endIO), nil
}
func (c *authorizedConn) Write(b []byte) (int, error) {
	if !c.beginIO() {
		return 0, ErrTunnelAuthorization
	}
	defer c.endIO()
	return c.Conn.Write(b)
}
func (c *authorizedConn) CloseWrite() error {
	if !c.beginIO() {
		return ErrTunnelAuthorization
	}
	defer c.endIO()
	return relay.CloseWrite(c.Conn)
}

func (c *authorizedConn) beginIO() bool {
	if c.revoked.Load() {
		return false
	}
	if c.admission == nil {
		return true
	}
	for n := c.work.Load(); n > 0; n = c.work.Load() {
		if c.work.CompareAndSwap(n, n+1) {
			if c.revoked.Load() {
				c.endIO()
				return false
			}
			return true
		}
	}
	return false
}
func (c *authorizedConn) endIO() {
	if c.admission != nil && c.work.Add(-1) == 0 {
		c.admission.Release()
	}
}
