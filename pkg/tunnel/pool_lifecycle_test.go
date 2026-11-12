package tunnel

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

func TestClosedPoolCannotReopen(t *testing.T) {
	opened := make(chan int, 8)
	p := NewMultiSessionPool("http", "unused:1", 1, func(context.Context, string, int) (Session, error) { return &rotationSession{opened: opened}, nil })
	_ = p.Close()
	if conn, err := p.OpenStream("127.0.0.1", 1234); err == nil {
		conn.Close()
		t.Fatal("closed pool reopened a stream")
	}
	if conn, err := p.OpenPacketStream("127.0.0.1", 1234); err == nil {
		conn.Close()
		t.Fatal("closed pool reopened a packet stream")
	}
	_ = p.Close()
}

func TestPoolCloseCancelsTLSHandshake(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	client, err := testNewClient(t, "tls_simple", listener.Addr().String(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var conn net.Conn
	select {
	case conn = <-accepted:
	case <-time.After(time.Second):
		t.Fatal("TLS dial did not connect")
	}
	done := make(chan struct{})
	go func() { _ = client.Close(); close(done) }()
	defer func() {
		conn.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("close did not finish")
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pool close did not cancel unresponsive TLS handshake")
	}
}

func TestPoolConcurrentOpenAndClose(t *testing.T) {
	for round := 0; round < 10; round++ {
		opened := make(chan int, 1024)
		p := NewMultiSessionPool("http", "unused:1", 4, func(_ context.Context, _ string, slot int) (Session, error) {
			return &rotationSession{slot: slot, opened: opened}, nil
		})
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 16; j++ {
					conn, err := p.OpenStream("127.0.0.1", 1234)
					if err == nil {
						conn.Close()
					}
				}
			}()
		}
		_ = p.Close()
		wg.Wait()
		if conn, err := p.OpenStream("127.0.0.1", 1234); err == nil {
			conn.Close()
			t.Fatal("pool revived after concurrent close")
		}
	}
}

func TestPoolCloseCancelsWarmupDial(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	p := NewMultiSessionPool("http", "unused:1", 1, func(ctx context.Context, _ string, _ int) (Session, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return nil, errors.New("test cleanup")
		}
	})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("warmup did not start")
	}
	done := make(chan struct{})
	go func() { _ = p.Close(); close(done) }()
	defer func() {
		close(release)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("Close did not finish during cleanup")
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel warmup dial")
	}
}

type noCreditSession struct{ rotationSession }

func (s *noCreditSession) OpenStream() (net.Conn, error) { return nil, context.DeadlineExceeded }

func TestTemporaryStreamFailureDoesNotCloseSession(t *testing.T) {
	sessions := []*noCreditSession{{}, {}}
	p := NewMultiSessionPool("quic", "unused:1", 2, func(_ context.Context, _ string, slot int) (Session, error) { return sessions[slot], nil })
	defer p.Close()
	_, _ = p.OpenStream("127.0.0.1", 1234)
	for _, session := range sessions {
		if session.IsClosed() {
			t.Fatal("temporary stream-credit timeout closed a healthy physical session")
		}
	}
}

func TestSharedReleaseIsIdempotent(t *testing.T) {
	m := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	key := sharedClientKey("testproto", "unused:1", 1, nil, ClientOptions{})
	client := &mockClient{}
	m.clients[key] = &SharedClientEntry{client: client, key: key}
	_, release1, err := m.AcquireClient("testproto", "unused:1", 1)
	if err != nil {
		t.Fatal(err)
	}
	_, release2, err := m.AcquireClient("testproto", "unused:1", 1)
	if err != nil {
		t.Fatal(err)
	}
	release1()
	release1()
	if client.closed {
		t.Fatal("duplicate release closed another owner's pool")
	}
	release2()
	if !client.closed {
		t.Fatal("last release did not close pool")
	}
}

func TestOldSharedReleaseCannotDeleteReplacement(t *testing.T) {
	m := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	key := sharedClientKey("testproto", "unused:1", 1, nil, ClientOptions{})
	m.clients[key] = &SharedClientEntry{client: &mockClient{}, key: key}
	_, release, err := m.AcquireClient("testproto", "unused:1", 1)
	if err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	replacement := &SharedClientEntry{client: &mockClient{}, key: key, refCount: 1}
	m.clients[key] = replacement
	release()
	if m.clients[key] != replacement {
		t.Fatal("old release deleted replacement pool")
	}
	m.CloseAll()
}
