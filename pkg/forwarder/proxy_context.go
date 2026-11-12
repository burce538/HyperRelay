package forwarder

import (
	"context"
	"sync"
	"time"

	"github.com/daeuniverse/outbound/netproxy"
)

type proxyAttemptKey struct{}
type proxySocket struct {
	conn netproxy.Conn
	stop func() bool
	done chan struct{}
}
type proxyAttempt struct {
	mu      sync.Mutex
	sockets []proxySocket
}
type guardedProxyBase struct {
	base  netproxy.Dialer
	owner *providerOwner
}

func (b guardedProxyBase) DialContext(ctx context.Context, network, addr string) (netproxy.Conn, error) {
	var conn netproxy.Conn
	var err error
	if b.owner != nil {
		conn, err = b.owner.dial(ctx, b.base, network, addr)
	} else {
		conn, err = b.base.DialContext(ctx, network, addr)
	}
	if err != nil {
		return nil, err
	}
	if attempt, ok := ctx.Value(proxyAttemptKey{}).(*proxyAttempt); ok {
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		}
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { conn.Close(); close(done) })
		attempt.mu.Lock()
		attempt.sockets = append(attempt.sockets, proxySocket{conn, stop, done})
		attempt.mu.Unlock()
	}
	// Preserve PacketConn and syscall capabilities needed by SOCKS/QUIC.
	return conn, nil
}
func (a *proxyAttempt) finish() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var first error
	for _, socket := range a.sockets {
		if !socket.stop() {
			<-socket.done
		}
		if err := socket.conn.SetDeadline(time.Time{}); err != nil && first == nil {
			first = err
		}
	}
	return first
}
