package tunnel

import (
	"context"
	"fmt"
	"net"
	"time"
)

const EstablishmentTimeout = 10 * time.Second

// A slot waiter must obey its caller's deadline even if prewarming owns it.
type contextMutex struct{ gate chan struct{} }

func (m *contextMutex) LockContext(ctx context.Context) error {
	select {
	case m.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (m *contextMutex) Lock()   { m.gate <- struct{}{} }
func (m *contextMutex) Unlock() { <-m.gate }

func (p *MultiSessionPool) establishmentContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, EstablishmentTimeout)
	stop := context.AfterFunc(p.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

func validateTarget(host string, port int) error {
	if len(host) == 0 || len(host) > 255 || port < 1 || port > 65535 {
		return fmt.Errorf("invalid tunnel target")
	}
	return nil
}

func openSessionStream(ctx context.Context, sess Session) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if contextual, ok := sess.(interface {
		OpenStreamContext(context.Context) (net.Conn, error)
	}); ok {
		return contextual.OpenStreamContext(ctx)
	}
	return sess.OpenStream()
}

// Remove only the establishment deadline on success. Wait for an in-flight
// cancellation callback before clearing it, so a late callback cannot poison
// a healthy long-lived connection.
func establishConn(ctx context.Context, conn net.Conn, exchange func() error) error {
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			abortStream(conn)
			return err
		}
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
		close(done)
	})
	err := exchange()
	if !stop() {
		<-done
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		err = conn.SetDeadline(time.Time{})
	}
	if err != nil {
		abortStream(conn)
	}
	return err
}

func abortStream(conn net.Conn) {
	_ = conn.SetDeadline(time.Now())
	if closer, ok := conn.(interface{ CloseContext(context.Context) error }); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = closer.CloseContext(ctx)
	} else {
		_ = conn.Close()
	}
}
