package forwarder

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/limiter"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

type clientKey struct {
	ip    [16]byte
	port  uint16
	zone  string
	local netip.Addr
}

func getClientKey(addr *net.UDPAddr) clientKey {
	var k clientKey
	k.port = uint16(addr.Port)
	k.zone = addr.Zone
	copy(k.ip[:], addr.IP.To16())
	return k
}

var globalUDPSessions = limiter.NewConcurrencyLimiter(4096)
var globalUDPBufferBudget = pool.UDPProcessBudget

// A packet may wait for establishment, the application queue and policy tokens
// for at most this long before a new write can begin. Once Write has begun the
// transport owns the bytes; this is not an end-to-end delivery deadline.
const DefaultUDPPacketMaxWait = 5 * time.Second

var errUDPPacketExpired = errors.New("UDP packet waiting budget exhausted")

type queuedPacket struct {
	packet      pool.Packet
	headerBytes uint8
	sampledAt   int64
	queuedAt    int64 // process-local monotonic nanoseconds
}

func (p queuedPacket) payloadSize() int { return len(p.packet.Bytes()) - int(p.headerBytes) }

type UDPSession struct {
	targetConn  net.Conn
	lastActive  atomic.Int64 // process-local monotonic nanoseconds
	queueSlots  pool.QueueSlots
	sendQueue   chan queuedPacket
	closeOnce   sync.Once
	stopOnce    sync.Once
	sendMu      sync.RWMutex
	closed      bool
	cancel      context.CancelFunc
	ctx         context.Context
	onClose     func()
	target      string
	closeReason atomic.Uint32
	admission   *resource.Lease // Close owns one handle; each actual worker forks
}

func (s *UDPSession) enqueuePacket(packet queuedPacket) bool {
	if !s.queueSlots.TryAcquire(cap(s.sendQueue)) {
		return false
	}
	if !s.enqueueReserved(packet) {
		s.queueSlots.Release()
		return false
	}
	return true
}

func (s *UDPSession) enqueueReserved(packet queuedPacket) bool {
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.closed {
		return false
	}
	select {
	case s.sendQueue <- packet:
		return true
	default:
		return false
	}
}

func (s *UDPSession) stopAdmission() {
	s.stopOnce.Do(func() {
		s.sendMu.Lock()
		s.closed = true
		close(s.sendQueue)
		s.sendMu.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
	})
}
func (s *UDPSession) Close() {
	s.stopAdmission()
	s.closeOnce.Do(func() {
		defer s.admission.Release()
		s.sendMu.RLock()
		conn := s.targetConn
		s.sendMu.RUnlock()
		if conn != nil {
			_ = conn.Close()
		}
		if s.onClose != nil {
			s.onClose()
		}
	})
}

// PacketReturnPath borrows data/address only for the duration of WriteToUDP.
// The caller owns this path and keeps it valid until PacketEngine.Close returns.
// The engine never closes it; a successful write is acceptance, not delivery proof.
type PacketReturnPath interface {
	WriteToUDP([]byte, *net.UDPAddr) (int, error)
}

// PacketEngineConfig is captured before admission. Policies may share a user
// parent; return-path ownership stays with the listening/dispatch adapter.
type PacketEngineConfig struct {
	RuleID       uint
	TargetAddr   string
	Dialer       DialFunc
	Policy       *RulePolicy
	LoadBalancer *LoadBalancer
	PendingPeer  string
	ReturnPath   PacketReturnPath
}

// PacketEngine owns UDP business sessions and packet queues, but no listener.
type PacketEngine struct {
	packetGate         sync.RWMutex // local admission/enqueue only; no I/O under this gate
	started            atomic.Bool
	startOnce          sync.Once
	returnPath         PacketReturnPath
	pathBound          bool   // packetGate; one listener/return binding per engine lifetime
	stopSource         func() // immutable managed-source deactivation/join, before admission
	ruleID             uint
	targetAddrStr      string
	dialer             DialFunc
	closed             atomic.Bool
	sessionTable       *udpSessionTable
	mu                 sync.Mutex // new-session admission/pending only; never acquired on hits
	wg                 sync.WaitGroup
	stop               chan struct{}
	closeOnce          sync.Once
	stopOnce           sync.Once
	ctx                context.Context
	cancel             context.CancelFunc
	pending            int
	pendingBudget      *resource.PendingBudget
	pendingPeer        string
	policy             *RulePolicy
	limited            bool
	lb                 *LoadBalancer
	maxSessions        int
	ownedSessions      atomic.Int64 // includes pending/retiring work, not just the lookup map
	maxPending         int
	queueDepth         int
	bufferBudget       *pool.ByteBudget
	packetArena        atomic.Pointer[pool.PacketArena]
	userBufferBudget   *pool.ByteBudget // captured from the shared user policy before Start
	policyDrops        atomic.Uint64
	resourceDrops      atomic.Uint64
	queueDrops         atomic.Uint64
	batchWrites        atomic.Uint64
	batchPackets       atomic.Uint64
	expiredDrops       atomic.Uint64
	returnExpiredDrops atomic.Uint64
	forwardWaitMaxNS   atomic.Int64
	returnWaitMaxNS    atomic.Int64
	dialErrors         atomic.Uint64
	readErrors         atomic.Uint64
	writeErrors        atomic.Uint64
	receivedPackets    atomic.Uint64
	forwardedPackets   atomic.Uint64
	receivedBytes      atomic.Uint64
	forwardedBytes     atomic.Uint64
	returnPackets      atomic.Uint64
	returnBytes        atomic.Uint64
	sessionsCreated    atomic.Uint64
	sessionsClosed     atomic.Uint64
	closedReasons      [6]atomic.Uint64
	queueWaitSamples   atomic.Uint64
	queueWaitNS        atomic.Uint64
	queueWaitMaxNS     atomic.Int64
}

func NewPacketEngine(cfg PacketEngineConfig) *PacketEngine {
	policy := cfg.Policy
	if policy == nil {
		policy = NewRulePolicy(0, 0, 0, nil)
	}
	lb := cfg.LoadBalancer
	if lb == nil {
		lb = NewLoadBalancer("round", []string{cfg.TargetAddr})
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &PacketEngine{ruleID: cfg.RuleID, targetAddrStr: cfg.TargetAddr, dialer: cfg.Dialer,
		policy: policy, lb: lb, pendingBudget: resource.ProcessPending(), pendingPeer: cfg.PendingPeer,
		returnPath: cfg.ReturnPath, pathBound: cfg.ReturnPath != nil, maxSessions: 1024, maxPending: 128, queueDepth: 128,
		bufferBudget: pool.NewByteBudget(32 * 1024 * 1024), sessionTable: &udpSessionTable{},
		stop: make(chan struct{}), ctx: ctx, cancel: cancel}
	e.captureUserBudget()
	return e
}

func (e *PacketEngine) captureUserBudget() {
	e.limited = hasPacketLimit(e.policy)
	e.userBufferBudget = nil
	for p := e.policy; p != nil; p = p.parent {
		if p.udpBuffers != nil {
			e.userBufferBudget = p.udpBuffers
			break
		}
	}
}

func (e *PacketEngine) attachReturnPath(path PacketReturnPath, stopSource ...func()) error {
	e.packetGate.Lock()
	defer e.packetGate.Unlock()
	if e.pathBound || e.started.Load() || e.closed.Load() || len(stopSource) > 1 {
		return errors.New("return path may bind once before packet admission")
	}
	e.returnPath = path
	e.pathBound = true
	if len(stopSource) == 1 {
		e.stopSource = stopSource[0]
	}
	return nil
}

// HandlePacket borrows a complete datagram and source address until it returns.
// Accepted queued data/address are copied; rejection retains neither. No dial,
// transport Close, return-path write or bandwidth wait runs synchronously here.
func (e *PacketEngine) HandlePacket(data []byte, source *net.UDPAddr, onTraffic func(uint, uint64)) {
	e.observeInbound(len(data))
	if source == nil || source.IP.To16() == nil || source.Port < 0 || source.Port > 65535 {
		e.resourceDrops.Add(1)
		return
	}
	e.forwardPacket(data, source, onTraffic)
}

func (f *PacketEngine) forwardPacket(data []byte, clientAddr *net.UDPAddr, onTraffic func(uint, uint64)) {
	queuedAt := packetNow()
	f.packetGate.RLock()
	var rejected error
	defer func() {
		f.packetGate.RUnlock()
		if rejected != nil {
			f.pendingBudget.ReportRejection(rejected)
		}
	}()
	rejected = f.forwardPacketOwned(data, nil, clientAddr, netip.Addr{}, onTraffic, queuedAt)
}

// The caller holds its endpoint dispatch read lock; StopAdmission deactivates
// that source and joins every callback before draining sessions or waiting work.
func (e *PacketEngine) handleManagedPacket(data []byte, source *net.UDPAddr, onTraffic func(uint, uint64)) error {
	return e.handleManagedPacketAt(data, source, onTraffic, packetNow())
}
func (e *PacketEngine) handleManagedPacketAt(data []byte, source *net.UDPAddr, onTraffic func(uint, uint64), arrival int64) error {
	return e.handleManagedDatagram(data, nil, source, netip.Addr{}, onTraffic, arrival)
}

func (e *PacketEngine) handleManagedDatagram(data, header []byte, source *net.UDPAddr, local netip.Addr, onTraffic func(uint, uint64), arrival int64) error {
	e.observeInbound(len(data))
	if source == nil || source.IP.To16() == nil || source.Port < 0 || source.Port > 65535 {
		e.resourceDrops.Add(1)
		return nil
	}
	return e.forwardPacketOwned(data, header, source, local, onTraffic, arrival)
}

// Only a held packetGate or the managed dispatch/join contract may enter here.
func (f *PacketEngine) forwardPacketOwned(data, header []byte, clientAddr *net.UDPAddr, local netip.Addr, onTraffic func(uint, uint64), queuedAt int64) (rejected error) {
	if f.closed.Load() {
		return
	}
	f.startOnce.Do(func() {
		if f.userBufferBudget != nil {
			f.packetArena.Store(pool.NewPacketArena(globalUDPBufferBudget, f.userBufferBudget, f.bufferBudget))
		} else {
			f.packetArena.Store(pool.NewPacketArena(globalUDPBufferBudget, f.bufferBudget))
		}
		f.started.Store(true)
		f.wg.Add(1)
		go func() { defer f.wg.Done(); f.gcLoop() }()
	})
	key := getClientKey(clientAddr)
	key.local = local

	sess := f.sessionTable.lookup(key)
	if sess == nil {
		shard := f.sessionTable.shard(key)
		shard.mu.Lock()
		sess = shard.sessions[key]
		var start udpSessionStart
		if sess == nil {
			sess, start, rejected = f.createSession(clientAddr)
			if sess != nil {
				if shard.sessions == nil {
					shard.sessions = make(map[clientKey]*UDPSession)
				}
				shard.sessions[key] = sess
			}
		}
		shard.mu.Unlock()
		if sess == nil {
			return
		}
		if start.work != nil {
			go f.establishSession(start.ctx, key, sess, start.source, onTraffic, start.cancelDial, start.work, start.operation)
		}
	}

	sess.packetActivity(queuedAt)

	// Reserve before touching packet storage, including under sustained overload.
	if !sess.queueSlots.TryAcquire(cap(sess.sendQueue)) {
		f.queueDrops.Add(1)
		return
	}
	var pkt pool.Packet
	var ok bool
	pkt, ok = f.packetArena.Load().Borrow(len(header) + len(data))
	if !ok {
		sess.queueSlots.Release()
		f.resourceDrops.Add(1)
		return
	}
	copy(pkt.Bytes()[copy(pkt.Bytes(), header):], data)

	packet := queuedPacket{packet: pkt, queuedAt: queuedAt, headerBytes: uint8(len(header))}
	if diagnostics.Enabled.Load() && f.receivedPackets.Load()%64 == 0 {
		packet.sampledAt = queuedAt
	}
	if !sess.enqueueReserved(packet) {
		sess.queueSlots.Release()
		f.queueDrops.Add(1)
		// 队列满（极端瞬时过载），非阻塞丢弃并立即归还 Buffer，绝不阻塞主读循环！
		pkt.Release()
	}
	return
}

// A later return may already have refreshed activity. CAS preserves the newest
// monotonic arrival without another clock read or wall-clock correction.
func (s *UDPSession) packetActivity(stamp int64) {
	for old := s.lastActive.Load(); stamp > old; old = s.lastActive.Load() {
		if s.lastActive.CompareAndSwap(old, stamp) {
			return
		}
	}
}

type udpSessionStart struct {
	ctx        context.Context
	source     *net.UDPAddr
	cancelDial context.CancelFunc
	work       *resource.Lease
	operation  *resource.Pending
}

// Called with one shard locked. Only misses enter this shared admission gate;
// no caller takes the gates in reverse order, and all I/O starts after unlock.
func (f *PacketEngine) createSession(clientAddr *net.UDPAddr) (*UDPSession, udpSessionStart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Pending sources are bounded and share one placeholder per source.
	// No network operation runs while the session map is locked.
	if f.pending >= f.maxPending || f.ownedSessions.Load() >= int64(f.maxSessions) {
		f.resourceDrops.Add(1)
		return nil, udpSessionStart{}, nil
	}
	operation, err := f.pendingBudget.Begin(f.ruleID)
	if err != nil {
		f.resourceDrops.Add(1)
		return nil, udpSessionStart{}, err
	}
	var created *UDPSession
	global := globalUDPSessions
	lease, denied := resource.Acquire(
		resource.Reservation{Acquire: global.Acquire, Release: global.Release},
		f.policy.admission(clientAddr),
		resource.Reservation{Acquire: func() bool { f.ownedSessions.Add(1); return true }, Release: func() {
			f.ownedSessions.Add(-1)
			if diagnostics.Enabled.Load() {
				f.sessionsClosed.Add(1)
				if reason := created.closeReason.Load(); reason > 0 && reason < uint32(len(f.closedReasons)) {
					f.closedReasons[reason].Add(1)
				}
			}
		}})
	if denied >= 0 {
		operation.End()
		if denied == 1 {
			f.policyDrops.Add(1)
		} else {
			f.resourceDrops.Add(1)
		}
		return nil, udpSessionStart{}, nil
	}
	lifeCtx, cancel := context.WithCancel(f.ctx)
	ctx, dialCancel := context.WithTimeout(lifeCtx, 10*time.Second)
	ctx = resource.WithPending(ctx, operation, f.pendingPeer)
	sess := &UDPSession{sendQueue: make(chan queuedPacket, f.queueDepth), ctx: lifeCtx, cancel: cancel}
	created = sess
	sess.admission = lease
	work := lease.Fork()
	if diagnostics.Enabled.Load() {
		f.sessionsCreated.Add(1)
	}
	sess.lastActive.Store(packetNow())
	f.pending++
	f.wg.Add(1)
	// The caller may reuse both its payload and address after HandlePacket.
	ownedAddr := *clientAddr
	ownedAddr.IP = append(net.IP(nil), clientAddr.IP...)
	return sess, udpSessionStart{ctx: ctx, source: &ownedAddr, cancelDial: dialCancel, work: work, operation: operation}, nil
}

// Remove only this generation: a delayed reader/sender exit must never remove
// a replacement session for the same source address.
const (
	udpClosedIdle uint32 = iota + 1
	udpClosedDial
	udpClosedRead
	udpClosedWrite
	udpClosedShutdown
)

func (f *PacketEngine) retireSession(key clientKey, session *UDPSession, reason ...uint32) {
	f.sessionTable.remove(key, session)
	if len(reason) > 0 {
		session.closeReason.CompareAndSwap(0, reason[0])
	}
	session.Close()
}

func (f *PacketEngine) expireSessions(now time.Time, idle time.Duration) {
	expired := f.sessionTable.detach(now, idle, false)
	for _, session := range expired {
		session.closeReason.CompareAndSwap(0, udpClosedIdle)
		session.Close()
	}
}

func (f *PacketEngine) gcLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-f.stop:
			return
		case <-ticker.C:
		}
		f.expireSessions(time.Now(), 60*time.Second)
	}
}

func (f *PacketEngine) StopAdmission() {
	f.stopOnce.Do(func() {
		f.packetGate.Lock()
		defer f.packetGate.Unlock()
		f.closed.Store(true)
		if f.stopSource != nil {
			f.stopSource()
		}
		if a := f.packetArena.Load(); a != nil {
			a.Close()
		}
		f.cancel()
		close(f.stop)
	})
}
func (f *PacketEngine) Close() error {
	f.closeOnce.Do(func() {
		f.StopAdmission()
		sessions := f.sessionTable.detach(time.Time{}, 0, true)
		for _, sess := range sessions {
			sess.closeReason.CompareAndSwap(0, udpClosedShutdown)
		}
		// Cancel every queue before any potentially slow transport Close, and
		// never hold the session index lock across third-party operations.
		for _, sess := range sessions {
			sess.stopAdmission()
		}
		queue := make(chan *UDPSession, len(sessions))
		var workers sync.WaitGroup
		for i := 0; i < 8 && i < len(sessions); i++ {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for s := range queue {
					s.Close()
				}
			}()
		}
		for _, sess := range sessions {
			queue <- sess
		}
		close(queue)
		workers.Wait()
		// The admission gate is stopped, and no new placeholder can be added. Closing
		// sockets unblocks I/O; senders drain and return all queued buffers.
		f.wg.Wait()
	})
	return nil
}

func (f *PacketEngine) establishSession(ctx context.Context, key clientKey, sess *UDPSession, clientAddr *net.UDPAddr, onTraffic func(uint, uint64), cancelDial context.CancelFunc, work *resource.Lease, operation *resource.Pending) {
	defer f.wg.Done()
	defer work.Release()
	defer operation.End()
	defer cancelDial()
	pending := true
	defer func() {
		if pending {
			f.mu.Lock()
			f.pending--
			f.mu.Unlock()
		}
	}()
	var conn net.Conn
	var err error
	var target string
	conn, target, err = f.lb.DialUDPWithFailover(ctx, f.dialer, clientAddr)

	if err == nil {
		sess.sendMu.Lock()
		if sess.closed {
			err = net.ErrClosed
		} else {
			sess.targetConn = conn
			sess.target = target
		}
		sess.sendMu.Unlock()
	}
	if err != nil {
		if resource.IsPendingRejected(err) {
			f.resourceDrops.Add(1)
			f.pendingBudget.ReportRejection(err)
		} else {
			f.dialErrors.Add(1)
		}
		if conn != nil {
			_ = conn.Close()
		}
		f.retireSession(key, sess, udpClosedDial)
		for pkt := range sess.sendQueue {
			sess.queueSlots.Release()
			pkt.packet.Release()
		}
		return
	}
	// The establishment timeout has no ownership over this established socket.
	f.mu.Lock()
	f.pending--
	f.mu.Unlock()
	pending = false
	cancelDial()
	raw := conn
	if tracked, ok := conn.(*lbTrackedConn); ok {
		raw = tracked.Conn
	}
	if udpC, ok := raw.(*net.UDPConn); ok {
		_ = udpC.SetReadBuffer(16 * 1024 * 1024)
		_ = udpC.SetWriteBuffer(16 * 1024 * 1024)
	}
	operation.End()
	sender, releaseSender, err := relay.BorrowIO(conn)
	if err != nil {
		f.retireSession(key, sess, udpClosedShutdown)
		for pkt := range sess.sendQueue {
			sess.queueSlots.Release()
			pkt.packet.Release()
		}
		return
	}
	defer releaseSender()
	f.wg.Add(1)
	reader := work.Fork()
	go func() {
		defer f.wg.Done()
		defer reader.Release()
		defer f.retireSession(key, sess, udpClosedRead)
		receiver, releaseReceiver, err := relay.BorrowIO(conn)
		if err != nil {
			return
		}
		defer releaseReceiver()
		if !key.local.IsValid() && f.nativeReturn(receiver, sess, clientAddr, onTraffic) {
			return
		}
		buf := pool.GetBuffer()
		defer pool.PutBuffer(buf)
		for {
			n, err := receiver.Read(*buf)
			if err != nil {
				if !f.closed.Load() && !sess.isClosed() {
					f.readErrors.Add(1)
					f.lb.UDPFailed(sess.target)
				}
				return
			}
			readyAt := packetNow()
			checkedAt, waitErr := waitUDPPacketAt(sess.ctx, f.policy, f.limited, n, readyAt+int64(DefaultUDPPacketMaxWait))
			if err := waitErr; err != nil {
				if errors.Is(err, errUDPPacketExpired) {
					f.returnExpiredDrops.Add(1)
					continue // Intentional expiry must not poison a healthy target.
				}
				return
			}
			if diagnostics.Enabled.Load() {
				diagnostics.Peak(&f.returnWaitMaxNS, checkedAt-readyAt)
			}
			sess.packetActivity(checkedAt)
			if f.returnPath != nil {
				written, writeErr := f.writeReturn((*buf)[:n], clientAddr, key.local)
				if writeErr != nil || written != n {
					if !f.closed.Load() && !sess.isClosed() {
						f.writeErrors.Add(1)
					}
					return
				}
				if written > 0 && onTraffic != nil {
					onTraffic(f.ruleID, uint64(written))
				}
				if diagnostics.Enabled.Load() {
					f.returnPackets.Add(1)
					f.returnBytes.Add(uint64(written))
				}
			}
		}
	}()
	defer f.retireSession(key, sess)
	if err := f.sendPackets(sender, sess, onTraffic); err != nil {
		if !f.closed.Load() && !sess.isClosed() {
			f.writeErrors.Add(1)
			f.lb.UDPFailed(sess.target)
		}
		f.retireSession(key, sess, udpClosedWrite)
		for p := range sess.sendQueue {
			sess.queueSlots.Release()
			p.packet.Release()
		}
	}
}

func (f *PacketEngine) writeReturn(data []byte, client *net.UDPAddr, local netip.Addr) (int, error) {
	if !local.IsValid() {
		return f.returnPath.WriteToUDP(data, client)
	}
	switch path := f.returnPath.(type) {
	case *ListenerLease:
		return path.writeDatagram(data, client, local)
	case *net.UDPConn:
		return relay.WriteUDPFrom(path, data, client, local)
	default:
		return 0, errors.New("UDP return path does not support source binding")
	}
}

func (s *UDPSession) isClosed() bool { s.sendMu.RLock(); defer s.sendMu.RUnlock(); return s.closed }

// Unrestricted traffic doesn't allocate a per-packet context/timer. Rate-limited
// traffic shares one deadline across parent and rule token waits. x/time/rate
// may reject immediately if its reservation would exceed that deadline; this
// is an intentional packet drop, not a failed backend.
func waitUDPPacket(ctx context.Context, policy *RulePolicy, size int, deadline time.Time) error {
	_, err := waitUDPPacketObserved(ctx, policy, size, deadline)
	return err
}

// Reuse the mandatory final expiry check for timing and activity. A second VM
// clock read per direction is unnecessary and can be expensive.
func waitUDPPacketObserved(ctx context.Context, policy *RulePolicy, size int, deadline time.Time) (time.Time, error) {
	stamp, err := waitUDPPacketAt(ctx, policy, hasPacketLimit(policy), size, packetStamp(deadline))
	return packetTime(stamp), err
}

func (f *PacketEngine) observePacketWait(pkt queuedPacket, checked int64) {
	if pkt.sampledAt != 0 && checked >= pkt.sampledAt {
		wait := checked - pkt.sampledAt
		f.queueWaitSamples.Add(1)
		f.queueWaitNS.Add(uint64(wait))
		diagnostics.Peak(&f.queueWaitMaxNS, wait)
	}
}

type UDPStats = diagnostics.UDPStats

func (f *PacketEngine) Stats() UDPStats {
	sessions, queued := f.sessionTable.stats()
	f.mu.Lock()
	pending := f.pending
	f.mu.Unlock()
	s := f.statsValues(sessions, queued, pending)
	s.QueueOwnedPackets, s.QueueOutsideChannel, _ = f.sessionTable.queueOwnership(context.Background())
	return s
}

func (f *PacketEngine) TryStats(ctx context.Context) (UDPStats, bool) {
	sessions, queued, complete := f.sessionTable.tryStats(ctx)
	pending := 0
	if f.mu.TryLock() {
		pending = f.pending
		f.mu.Unlock()
	} else {
		complete = false
	}
	s := f.statsValues(sessions, queued, pending)
	var slotsComplete bool
	s.QueueOwnedPackets, s.QueueOutsideChannel, slotsComplete = f.sessionTable.queueOwnership(ctx)
	complete = complete && slotsComplete
	s.Partial = !complete
	return s, complete
}

func (f *PacketEngine) statsValues(sessions, queued, pending int) UDPStats {
	cached, cacheAvailable := f.packetArena.Load().CachedBytes()
	var user *resource.WorkStats
	if b := f.userBufferBudget; b != nil {
		user = &resource.WorkStats{Available: true, Used: b.Used(), Peak: b.Peak(), Limit: b.Limit(), Denied: b.Denied()}
	}
	return UDPStats{BatchWrites: f.batchWrites.Load(), BatchPackets: f.batchPackets.Load(), CachedBufferBytes: cached, BufferCacheAvailable: cacheAvailable, OwnedSessions: f.ownedSessions.Load(), SessionLimit: f.maxSessions, PendingLimit: f.maxPending, QueueDepth: f.queueDepth, BufferLimit: f.bufferBudget.Limit(), BufferDenied: f.bufferBudget.Denied(), UserBuffer: user, Sessions: sessions, Pending: pending, QueuedPackets: queued, QueuedBufferBytes: f.bufferBudget.Used(), PeakBufferBytes: f.bufferBudget.Peak(),
		PolicyDrops: f.policyDrops.Load(), ResourceDrops: f.resourceDrops.Load(), QueueDrops: f.queueDrops.Load(), DialErrors: f.dialErrors.Load(), ReadErrors: f.readErrors.Load(), WriteErrors: f.writeErrors.Load(),
		PacketMaxWaitMS: DefaultUDPPacketMaxWait.Milliseconds(), ExpiredDrops: f.expiredDrops.Load(), ReturnExpiredDrops: f.returnExpiredDrops.Load(), ForwardWaitMaxNS: f.forwardWaitMaxNS.Load(), ReturnWaitMaxNS: f.returnWaitMaxNS.Load(),
		ReceivedPackets: f.receivedPackets.Load(), ReceivedBytes: f.receivedBytes.Load(), ForwardedPackets: f.forwardedPackets.Load(), ForwardedBytes: f.forwardedBytes.Load(), ReturnPackets: f.returnPackets.Load(), ReturnBytes: f.returnBytes.Load(),
		SessionsCreated: f.sessionsCreated.Load(), SessionsClosed: f.sessionsClosed.Load(), ClosedIdle: f.closedReasons[udpClosedIdle].Load(), ClosedDial: f.closedReasons[udpClosedDial].Load(), ClosedRead: f.closedReasons[udpClosedRead].Load(), ClosedWrite: f.closedReasons[udpClosedWrite].Load(), ClosedShutdown: f.closedReasons[udpClosedShutdown].Load(),
		QueueWaitSamples: f.queueWaitSamples.Load(), QueueWaitNS: f.queueWaitNS.Load(), QueueWaitMaxNS: f.queueWaitMaxNS.Load()}
}

func (f *PacketEngine) observeInbound(n int) {
	f.receivedPackets.Add(1)
	if diagnostics.Enabled.Load() {
		f.receivedBytes.Add(uint64(n))
	}
}

func UDPGlobalResources() (bufferBytes, peakBytes, sessions int64) {
	return globalUDPBufferBudget.Used(), globalUDPBufferBudget.Peak(), globalUDPSessions.Current()
}
func UDPResourceDiagnostics() map[string]resource.WorkStats {
	return map[string]resource.WorkStats{"udp_buffer_bytes": {Available: true, Used: globalUDPBufferBudget.Used(), Peak: globalUDPBufferBudget.Peak(), Limit: globalUDPBufferBudget.Limit(), Denied: globalUDPBufferBudget.Denied()}, "udp_sessions": {Available: true, Used: globalUDPSessions.Current(), Peak: globalUDPSessions.Peak(), Limit: globalUDPSessions.Limit(), Denied: globalUDPSessions.Denied()}}
}
