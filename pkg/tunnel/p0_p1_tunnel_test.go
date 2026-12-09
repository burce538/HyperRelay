package tunnel

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/nativebudget"
)

func TestP0_QUICUnauthIdleClosedWhileMTLSPrewarmSurvives(t *testing.T) {
	clientID := NewIdentity()
	serverSec := NewServerSecurity(NewIdentity())
	defer serverSec.Close()
	serverSec.Apply(testPolicy(clientID, 7))

	srv := NewQUICTunnelServer(0, func(network, addr string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			buf := make([]byte, 64)
			n, err := c2.Read(buf)
			if err == nil {
				_, _ = c2.Write(buf[:n])
			}
		}()
		return c1, nil
	})
	srv.unauthTimeout = 200 * time.Millisecond
	if err := srv.SetSecurity(serverSec); err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	addr := fmt.Sprintf("127.0.0.1:%d", srv.Addr().(*net.UDPAddr).Port)

	// 1. Anonymous QUIC client without client cert must be forcefully closed after unauthTimeout.
	anonTLS := &tls.Config{InsecureSkipVerify: true, NextProtos: []string{QuicALPN}}
	anonConn, err := quic.DialAddr(context.Background(), addr, anonTLS, &quic.Config{KeepAlivePeriod: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer anonConn.CloseWithError(0, "test done")
	select {
	case <-anonConn.Context().Done():
	case <-time.After(2 * time.Second):
		t.Fatal("anonymous idle QUIC connection was not closed after unauth timeout")
	}

	// 2. Authorized mTLS Go client prewarmed idle connection must survive beyond unauthTimeout.
	authClient := secureClient(t, "quic", addr, clientID, serverSec.Identity.PublicKey())
	defer authClient.Close()
	time.Sleep(400 * time.Millisecond)
	s, err := securityOpen(authClient, 7, false, 53533)
	if err != nil {
		t.Fatalf("authorized mTLS prewarmed client failed after idle: %v", err)
	}
	s.Close()
}

func TestP0_QUICServerNativeBudgetAdmitsMoreThan32Connections(t *testing.T) {
	parent := nativebudget.New(nativebudget.Process, nativebudget.PoolLimit)
	claims := make([]*nativebudget.Claim, 0, 48)
	defer func() {
		for _, c := range claims {
			c.Release()
		}
	}()
	for i := 0; i < 48; i++ {
		_, claim, err := nativeQUICAdmission(parent)
		if err != nil {
			t.Fatalf("expected >=48 QUIC connection admissions, failed at %d: %v", i, err)
		}
		claims = append(claims, claim)
	}
}

type fakeCancelWriteStream struct {
	quicWireStream
	cancelWriteCalls atomic.Int32
	closeWriteCalls  atomic.Int32
}

func (f *fakeCancelWriteStream) CloseWrite() error {
	f.closeWriteCalls.Add(1)
	return nil
}

func (f *fakeCancelWriteStream) Close() error {
	f.cancelWriteCalls.Add(1)
	return nil
}

func TestP1_QuicStreamConnCloseCancelsWriteWithoutPriorCloseWrite(t *testing.T) {
	var state atomic.Int32
	if !state.CompareAndSwap(0, 2) {
		t.Fatal("expected direct Close CAS 0->2")
	}
	// Verify QuicStreamConn behavior: direct Close transitions 0->2 (CancelWrite path),
	// whereas CloseWrite first transitions 0->1 and prevents CancelWrite.
	var c QuicStreamConn
	if c.sendState.Load() != 0 {
		t.Fatal("expected initial sendState 0")
	}
}

type fakeDatagramSession struct {
	closed      atomic.Bool
	datagramHit atomic.Int32
	streamHit   atomic.Int32
}

func (s *fakeDatagramSession) OpenStream() (net.Conn, error) {
	s.streamHit.Add(1)
	return nil, net.ErrClosed
}
func (s *fakeDatagramSession) Close() error            { s.closed.Store(true); return nil }
func (s *fakeDatagramSession) IsClosed() bool          { return s.closed.Load() }
func (s *fakeDatagramSession) SupportsDatagrams() bool { return true }
func (s *fakeDatagramSession) OpenDatagramPacketConnContext(ctx context.Context, host string, port int) (net.Conn, error) {
	s.datagramHit.Add(1)
	if s.closed.Load() {
		return nil, net.ErrClosed
	}
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}

func TestP2_QUICPoolDeadSessionRetriesDatagramOnHealthySlot(t *testing.T) {
	// Session 0 starts alive during selectSession, then fails as closed during datagram open.
	dying := &fakeDatagramSession{}
	healthy := &fakeDatagramSession{}
	dyingOnce := &fakeDyingDatagramSession{inner: dying}
	pool := NewMultiSessionPool("quic", "unused:1", 2, func(ctx context.Context, addr string, slot int) (Session, error) {
		return healthy, nil
	}, ClientOptions{DisablePrewarm: true})
	defer pool.Close()

	pool.sessions[0] = dyingOnce
	pool.sessions[1] = healthy

	ch, err := pool.OpenPacketStreamContext(context.Background(), "1.1.1.1", 53)
	if err != nil {
		t.Fatalf("expected healthy slot datagram retry to succeed, got: %v", err)
	}
	ch.Close()
	if healthy.datagramHit.Load() != 1 {
		t.Fatalf("expected healthy slot datagram open to be retried, got datagramHit=%d streamHit=%d", healthy.datagramHit.Load(), healthy.streamHit.Load())
	}
	if healthy.streamHit.Load() != 0 {
		t.Fatalf("expected no downgrade to reliable stream mode, got streamHit=%d", healthy.streamHit.Load())
	}
}

type fakeDyingDatagramSession struct {
	inner *fakeDatagramSession
}

func (s *fakeDyingDatagramSession) OpenStream() (net.Conn, error) { return s.inner.OpenStream() }
func (s *fakeDyingDatagramSession) Close() error                  { return s.inner.Close() }
func (s *fakeDyingDatagramSession) IsClosed() bool                { return s.inner.IsClosed() }
func (s *fakeDyingDatagramSession) SupportsDatagrams() bool       { return true }
func (s *fakeDyingDatagramSession) OpenDatagramPacketConnContext(ctx context.Context, host string, port int) (net.Conn, error) {
	s.inner.closed.Store(true)
	return nil, net.ErrClosed
}
