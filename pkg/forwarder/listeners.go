package forwarder

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

// ListenerManager owns physical sockets. Leases are inert until the rule's
// commit point; retiring a lease never closes a socket retained for a handoff.
type ListenerManager struct {
	mu       sync.Mutex
	ports    map[string]*managedListener
	tlsMuxes map[string]*tlsPortMux
	budget   *resource.WorkBudget
}

type managedListener struct {
	manager     *ListenerManager
	key         string
	refs        int // manager.mu
	leases      int // manager.mu; a pin may bridge zero leases, never two owners
	tcp         net.Listener
	udp         *net.UDPConn
	destination atomic.Bool
	stats       diagnostics.SocketStats
	mu          sync.RWMutex
	current     *ListenerLease
	wg          sync.WaitGroup
	budget      *resource.WorkBudget
}

type ListenerLease struct {
	endpoint         *managedListener
	queue            chan net.Conn
	done             chan struct{}
	onPacket         func([]byte, *net.UDPAddr, netip.Addr, int64) error
	onPacketRejected func(error)
	closed           bool // endpoint.mu
	once             sync.Once
}

func NewListenerManager() *ListenerManager {
	return &ListenerManager{
		ports:    make(map[string]*managedListener),
		tlsMuxes: make(map[string]*tlsPortMux),
		budget:   resource.ProcessListeners(),
	}
}

func (m *ListenerManager) Prepare(network string, port int, loopback ...bool) (*ListenerLease, error) {
	return m.prepare(network, port, listenerHost(loopback), false)
}

func (m *ListenerManager) prepare(network string, port int, host string, destination bool) (*ListenerLease, error) {
	key := network + net.JoinHostPort(host, strconv.Itoa(port))
	m.mu.Lock()
	if network == "tcp" && m.tlsMuxes[key] != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("listener already owned by TLS inbound mux: %s", key)
	}
	e := m.ports[key]
	if e != nil && e.leases != 0 {
		m.mu.Unlock()
		return nil, fmt.Errorf("listener already owned: %s", key)
	}
	if e == nil {
		if !m.budget.TryAcquire() {
			m.mu.Unlock()
			m.budget.ReportRejection()
			return nil, resource.ErrListenerCapacity
		}
		e = &managedListener{manager: m, key: key, budget: m.budget}
		var err error
		if network == "tcp" {
			e.tcp, err = net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		} else if network == "udp" {
			e.udp, err = net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(host), Port: port})
			if err == nil && destination {
				if err = relay.EnableUDPDestination(e.udp); err != nil {
					_ = e.udp.Close()
				} else {
					e.destination.Store(true)
				}
			}
			if err == nil {
				r, w := e.udp.SetReadBuffer(16*1024*1024), e.udp.SetWriteBuffer(16*1024*1024)
				e.stats = diagnostics.SocketBuffers(e.udp)
				e.stats.ReadSetFailed, e.stats.WriteSetFailed = r != nil, w != nil
			}
		} else {
			err = fmt.Errorf("unsupported listener network")
		}
		if err != nil {
			m.budget.Release()
			m.mu.Unlock()
			return nil, err
		}
		m.ports[key] = e
		e.start()
	}
	e.refs++
	e.leases++
	m.mu.Unlock()
	return &ListenerLease{endpoint: e, queue: make(chan net.Conn, 64), done: make(chan struct{})}, nil
}

// Pin retains only an existing socket, without binding or enabling dispatch.
func listenerHost(loopback []bool) string {
	if len(loopback) > 0 && loopback[0] {
		return "127.0.0.1"
	}
	return ""
}

func (m *ListenerManager) Pin(network string, port int, loopback ...bool) func() {
	m.mu.Lock()
	if strings.HasPrefix(network, "tls:") {
		mux := m.tlsMuxes["tcp"+net.JoinHostPort(listenerHost(loopback), strconv.Itoa(port))]
		if mux != nil {
			mux.refs++
		}
		m.mu.Unlock()
		var once sync.Once
		return func() {
			once.Do(func() {
				if mux != nil {
					mux.release(false, nil, 0)
				}
			})
		}
	}
	e := m.ports[network+net.JoinHostPort(listenerHost(loopback), strconv.Itoa(port))]
	if e != nil {
		e.refs++
	}
	m.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			if e != nil {
				e.release(false)
			}
		})
	}
}

func (e *managedListener) start() {
	n := 1
	if e.udp != nil {
		n = 2
	}
	for i := 0; i < n; i++ {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			if e.tcp != nil {
				for {
					c, err := e.tcp.Accept()
					if err != nil {
						if errors.Is(err, net.ErrClosed) {
							return
						}
						time.Sleep(5 * time.Millisecond)
						continue
					}
					e.mu.RLock()
					accepted := false
					if l := e.current; l != nil && !l.closed {
						select {
						case l.queue <- c:
							accepted = true
						default:
						}
					}
					e.mu.RUnlock()
					if !accepted {
						_ = c.Close()
					}
				}
			}
			reader := relay.NewUDPBatchReaderWithDestination(e.udp, &e.destination)
			defer reader.Close()
			for {
				messages, err := reader.Read()
				if err != nil {
					if errors.Is(err, net.ErrClosed) {
						return
					}
					time.Sleep(5 * time.Millisecond)
					continue
				}
				arrival := packetNow()
				for _, message := range messages {
					// This callback performs bounded local admission/enqueue only. No
					// dialing, Close, or token wait is allowed under the dispatch lock.
					e.mu.RLock()
					var rejected error
					var report func(error)
					if l := e.current; l != nil && !l.closed && l.onPacket != nil {
						rejected = l.onPacket(message.Data, message.Addr, message.Local, arrival)
						report = l.onPacketRejected
					}
					e.mu.RUnlock()
					// Slow diagnostics own no admitted packet and must not hold the
					// physical endpoint's generation / deactivation barrier.
					if rejected != nil && report != nil {
						report(rejected)
					}
				}
				reader.Release()
			}
		}()
	}
}

func (e *managedListener) release(lease bool) {
	m := e.manager
	m.mu.Lock()
	e.refs--
	if lease {
		e.leases--
	}
	last := e.refs == 0
	if last {
		delete(m.ports, e.key)
		if e.tcp != nil {
			_ = e.tcp.Close()
		} else {
			_ = e.udp.Close()
		}
	}
	m.mu.Unlock()
	if last {
		e.wg.Wait()
		e.budget.Release()
	}
}

func (l *ListenerLease) Activate() {
	e := l.endpoint
	e.mu.Lock()
	defer e.mu.Unlock()
	if !l.closed {
		e.current = l
	}
}
func (l *ListenerLease) Deactivate() {
	e := l.endpoint
	e.mu.Lock()
	if e.current == l {
		e.current = nil
	}
	e.mu.Unlock()
}
func (l *ListenerLease) Close() error {
	l.once.Do(func() {
		e := l.endpoint
		e.mu.Lock()
		l.closed = true
		if e.current == l {
			e.current = nil
		}
		close(l.done)
		e.mu.Unlock()
		for {
			select {
			case c := <-l.queue:
				_ = c.Close()
			default:
				e.release(true)
				return
			}
		}
	})
	return nil
}
func (l *ListenerLease) Accept() (net.Conn, error) {
	select {
	case <-l.done:
		return nil, net.ErrClosed
	case c := <-l.queue:
		l.endpoint.mu.RLock()
		valid := !l.closed && l.endpoint.current == l
		l.endpoint.mu.RUnlock()
		if !valid {
			_ = c.Close()
			return nil, net.ErrClosed
		}
		return c, nil
	}
}
func (l *ListenerLease) Addr() net.Addr {
	if l.endpoint.tcp != nil {
		return l.endpoint.tcp.Addr()
	}
	return l.endpoint.udp.LocalAddr()
}
func (l *ListenerLease) LocalAddr() net.Addr { return l.Addr() }

// SameSocket reports physical ownership identity, without exposing the socket.
func (l *ListenerLease) SameSocket(other *ListenerLease) bool {
	return other != nil && l.endpoint == other.endpoint
}
func (l *ListenerLease) WriteToUDP(data []byte, addr *net.UDPAddr) (int, error) {
	return l.writeDatagram(data, addr, netip.Addr{})
}

func (l *ListenerLease) writeDatagram(data []byte, addr *net.UDPAddr, source netip.Addr) (int, error) {
	e := l.endpoint
	e.mu.RLock()
	valid := !l.closed && e.current == l
	e.mu.RUnlock()
	if !valid {
		return 0, net.ErrClosed
	}
	// Already admitted writes may finish during retirement. The coordinator
	// waits for the old forwarder's workers before activating a replacement.
	if source.IsValid() {
		return relay.WriteUDPFrom(e.udp, data, addr, source)
	}
	return e.udp.WriteToUDP(data, addr)
}

func (f *TCPForwarder) PrepareListener(m *ListenerManager, onTraffic func(uint, uint64), loopback ...bool) (*ListenerLease, error) {
	l, err := m.Prepare("tcp", f.listenPort, loopback...)
	if err != nil {
		return nil, err
	}
	f.serve(l, onTraffic)
	return l, nil
}
func (f *UDPForwarder) PrepareListener(m *ListenerManager, onTraffic func(uint, uint64), loopback ...bool) (*ListenerLease, error) {
	destination := f.proxyV2 || f.sourceBind
	l, err := m.prepare("udp", f.listenPort, listenerHost(loopback), destination)
	if err != nil {
		return nil, err
	}
	if destination && !l.endpoint.destination.Load() {
		if err := relay.EnableUDPDestination(l.endpoint.udp); err != nil {
			_ = l.Close()
			return nil, fmt.Errorf("UDP destination metadata: %w", err)
		}
		l.endpoint.destination.Store(true)
	}
	if !destination {
		l.endpoint.destination.Store(false)
	}
	if err := f.PacketEngine.attachReturnPath(l, l.Deactivate); err != nil {
		_ = l.Close()
		return nil, err
	}
	f.listener = l
	f.socketStats = l.endpoint.stats
	port := uint16(l.endpoint.udp.LocalAddr().(*net.UDPAddr).Port)
	l.onPacket = func(data []byte, addr *net.UDPAddr, local netip.Addr, arrival int64) error {
		return f.handleDatagram(data, addr, netip.AddrPortFrom(local, port), onTraffic, arrival)
	}
	l.onPacketRejected = func(err error) { f.pendingBudget.ReportRejectionAsync(err) }
	return l, nil
}
