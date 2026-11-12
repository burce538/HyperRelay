package forwarder

import (
	"context"
	"errors"
	"github.com/daeuniverse/outbound/netproxy"
	"io"
	"net"
	"net/netip"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
	"sync"
	"sync/atomic"
	"syscall"
)

var ErrProviderCapacity = errors.New("provider physical admission rejected")

type providerAdmissionError struct{}

func (providerAdmissionError) Error() string           { return ErrProviderCapacity.Error() }
func (providerAdmissionError) AdmissionRejected() bool { return true }
func (providerAdmissionError) TargetFailure() bool     { return false }

type providerOwner struct {
	ctx             context.Context
	cancel          context.CancelFunc
	mu              sync.Mutex
	closed          bool
	once            sync.Once
	conns           map[*providerConn]struct{}
	pending, active sync.WaitGroup
	process, local  *resource.WorkBudget
}

func newProviderOwner(process *resource.WorkBudget, limit int64) *providerOwner {
	ctx, cancel := context.WithCancel(context.Background())
	return &providerOwner{ctx: ctx, cancel: cancel, conns: make(map[*providerConn]struct{}), process: process, local: resource.NewProviderPhysicalBudget(limit)}
}
func (o *providerOwner) dial(parent context.Context, base netproxy.Dialer, network, address string) (netproxy.Conn, error) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return nil, net.ErrClosed
	}
	o.pending.Add(1)
	o.mu.Unlock()
	defer o.pending.Done()
	lease, denied := resource.Acquire(resource.Reservation{Acquire: o.process.TryAcquire, Release: o.process.Release}, resource.Reservation{Acquire: o.local.TryAcquire, Release: o.local.Release})
	if denied >= 0 {
		return nil, providerAdmissionError{}
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(o.ctx, cancel)
	defer stop()
	defer cancel()
	conn, err := base.DialContext(ctx, network, address)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil || conn == nil {
		if conn != nil {
			conn.Close()
		}
		lease.Release()
		if err == nil {
			err = net.ErrClosed
		}
		return nil, err
	}
	c := &providerConn{Conn: conn, owner: o, lease: lease}
	c.work.Store(1)
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		conn.Close()
		lease.Release()
		return nil, net.ErrClosed
	}
	o.conns[c] = struct{}{}
	o.active.Add(1)
	o.mu.Unlock()
	if packet, ok := conn.(netproxy.PacketConn); ok {
		p := &providerPacketConn{providerConn: c, packet: packet}
		if raw, ok := conn.(interface {
			SyscallConn() (syscall.RawConn, error)
		}); ok {
			return &providerRawPacketConn{providerPacketConn: p, raw: raw}, nil
		}
		return p, nil
	}
	return c, nil
}
func (o *providerOwner) Close() error {
	o.once.Do(func() {
		o.mu.Lock()
		o.closed = true
		o.cancel()
		all := make([]*providerConn, 0, len(o.conns))
		for c := range o.conns {
			all = append(all, c)
		}
		o.mu.Unlock()
		queue := make(chan *providerConn, len(all))
		var wg sync.WaitGroup
		for i := 0; i < 8 && i < len(all); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for c := range queue {
					c.Close()
				}
			}()
		}
		for _, c := range all {
			queue <- c
		}
		close(queue)
		wg.Wait()
		o.pending.Wait()
		o.active.Wait()
	})
	return nil
}

type providerConn struct {
	netproxy.Conn
	owner  *providerOwner
	lease  *resource.Lease
	closed atomic.Bool
	work   atomic.Int64
	once   sync.Once
}

func (c *providerConn) begin() bool {
	if c.closed.Load() {
		return false
	}
	for n := c.work.Load(); n > 0; n = c.work.Load() {
		if c.work.CompareAndSwap(n, n+1) {
			if c.closed.Load() {
				c.end()
				return false
			}
			return true
		}
	}
	return false
}
func (c *providerConn) end() {
	if c.work.Add(-1) == 0 {
		c.lease.Release()
		c.owner.mu.Lock()
		delete(c.owner.conns, c)
		c.owner.mu.Unlock()
		c.owner.active.Done()
	}
}

// Only direct, known consumers can opt in. Third-party provider wrappers do not
// forward this interface, so their unknown internal I/O keeps begin/end.
func (c *providerConn) BorrowIO() (net.Conn, func(), error) {
	if !c.begin() {
		return nil, nil, net.ErrClosed
	}
	base := &NetproxyConnWrapper{Conn: c.Conn, localAddr: c.LocalAddr(), remoteAddr: c.RemoteAddr()}
	view := &relay.WorkerIO{Conn: base, Owner: c, Check: func() error {
		if c.closed.Load() {
			return net.ErrClosed
		}
		return nil
	}}
	return view, relay.ReleaseIO(func() {}, c.end), nil
}
func (c *providerConn) Read(b []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.end()
	return c.Conn.Read(b)
}
func (c *providerConn) Write(b []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.end()
	return c.Conn.Write(b)
}
func (c *providerConn) Close() error {
	var e error
	c.once.Do(func() { c.closed.Store(true); e = c.Conn.Close(); c.end() })
	return e
}
func (c *providerConn) LocalAddr() net.Addr {
	if n, ok := c.Conn.(net.Conn); ok {
		return n.LocalAddr()
	}
	return &net.TCPAddr{}
}
func (c *providerConn) RemoteAddr() net.Addr {
	if n, ok := c.Conn.(net.Conn); ok {
		return n.RemoteAddr()
	}
	return &net.TCPAddr{}
}
func (c *providerConn) CloseWrite() error {
	if !c.begin() {
		return net.ErrClosed
	}
	defer c.end()
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return errors.ErrUnsupported
}

type providerPacketConn struct {
	*providerConn
	packet netproxy.PacketConn
}

func (c *providerPacketConn) ReadFrom(b []byte) (int, netip.AddrPort, error) {
	if !c.begin() {
		return 0, netip.AddrPort{}, net.ErrClosed
	}
	defer c.end()
	return c.packet.ReadFrom(b)
}
func (c *providerPacketConn) WriteTo(b []byte, a string) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.end()
	return c.packet.WriteTo(b, a)
}
func (c *providerPacketConn) ReadMsgUDP(b, oob []byte) (int, int, int, *net.UDPAddr, error) {
	if !c.begin() {
		return 0, 0, 0, nil, net.ErrClosed
	}
	defer c.end()
	if p, ok := c.packet.(interface {
		ReadMsgUDP([]byte, []byte) (int, int, int, *net.UDPAddr, error)
	}); ok {
		return p.ReadMsgUDP(b, oob)
	}
	return 0, 0, 0, nil, errors.ErrUnsupported
}
func (c *providerPacketConn) WriteMsgUDP(b, oob []byte, a *net.UDPAddr) (int, int, error) {
	if !c.begin() {
		return 0, 0, net.ErrClosed
	}
	defer c.end()
	if p, ok := c.packet.(interface {
		WriteMsgUDP([]byte, []byte, *net.UDPAddr) (int, int, error)
	}); ok {
		return p.WriteMsgUDP(b, oob, a)
	}
	return 0, 0, errors.ErrUnsupported
}
func (c *providerPacketConn) SetReadBuffer(n int) error {
	if p, ok := c.packet.(interface{ SetReadBuffer(int) error }); ok {
		return p.SetReadBuffer(n)
	}
	return errors.ErrUnsupported
}
func (c *providerPacketConn) SetWriteBuffer(n int) error {
	if p, ok := c.packet.(interface{ SetWriteBuffer(int) error }); ok {
		return p.SetWriteBuffer(n)
	}
	return errors.ErrUnsupported
}

type providerRawPacketConn struct {
	*providerPacketConn
	raw interface {
		SyscallConn() (syscall.RawConn, error)
	}
}

func (c *providerRawPacketConn) SyscallConn() (syscall.RawConn, error) { return c.raw.SyscallConn() }

// Start both shutdown directions before joining: a provider can need raw socket
// closure to exit, while raw I/O can need the provider's cancellation to exit.
func ownedProviderClose(owner *providerOwner, provider any) func() error {
	var once sync.Once
	var result error
	return func() error {
		once.Do(func() {
			if closer, ok := provider.(io.Closer); ok {
				done := make(chan error, 1)
				go func() { done <- closer.Close() }()
				owner.Close()
				result = <-done
			} else {
				result = owner.Close()
			}
		})
		return result
	}
}
