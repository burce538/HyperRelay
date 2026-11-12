package tunnel

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

type rotationConn struct {
	net.Conn
	ack *bytes.Reader
}

func (c *rotationConn) Read(p []byte) (int, error)       { return c.ack.Read(p) }
func (c *rotationConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *rotationConn) Close() error                     { return nil }
func (c *rotationConn) SetDeadline(time.Time) error      { return nil }
func (c *rotationConn) SetReadDeadline(time.Time) error  { return nil }
func (c *rotationConn) SetWriteDeadline(time.Time) error { return nil }

type rotationSession struct {
	slot   int
	opened chan int
	closed atomic.Bool
}

func (s *rotationSession) OpenStream() (net.Conn, error) {
	s.opened <- s.slot
	return &rotationConn{ack: bytes.NewReader([]byte{0})}, nil
}
func (s *rotationSession) IsClosed() bool { return s.closed.Load() }
func (s *rotationSession) Close() error   { s.closed.Store(true); return nil }

func TestPacketPoolUsesEverySlot(t *testing.T) {
	for _, size := range []int{1, 2, 4} {
		opened := make(chan int, 128)
		p := NewMultiSessionPool("http", "unused:1", size, func(_ context.Context, _ string, slot int) (Session, error) {
			return &rotationSession{slot: slot, opened: opened}, nil
		})
		counts := make([]int, size)
		for i := 0; i < size*8; i++ {
			conn, err := p.OpenPacketStream("127.0.0.1", 1234)
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.Close()
			counts[<-opened]++
		}
		_ = p.Close()
		for slot, count := range counts {
			if count != 8 {
				t.Errorf("pool=%d slot=%d streams=%d want 8; all=%v", size, slot, count, counts)
			}
		}
	}
}

func TestMixedPacketAndTCPPoolRotation(t *testing.T) {
	opened := make(chan int, 128)
	p := NewMultiSessionPool("http", "unused:1", 4, func(_ context.Context, _ string, slot int) (Session, error) {
		return &rotationSession{slot: slot, opened: opened}, nil
	})
	defer p.Close()
	for i := 0; i < 16; i++ {
		var conn net.Conn
		var err error
		if i%3 == 0 {
			conn, err = p.OpenStream("127.0.0.1", 1234)
		} else {
			conn, err = p.OpenPacketStream("127.0.0.1", 1234)
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
		if got, want := <-opened, (i+1)%4; got != want {
			t.Errorf("request=%d slot=%d want=%d", i, got, want)
		}
	}
}

func TestPacketPoolSkipsFailedDialSlot(t *testing.T) {
	opened := make(chan int, 128)
	p := NewMultiSessionPool("http", "unused:1", 4, func(_ context.Context, _ string, slot int) (Session, error) {
		if slot == 1 {
			return nil, errors.New("injected unavailable slot")
		}
		return &rotationSession{slot: slot, opened: opened}, nil
	})
	defer p.Close()
	conn, err := p.OpenPacketStream("127.0.0.1", 1234)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := <-opened; got != 2 {
		t.Fatalf("fallback slot=%d want=2", got)
	}
}

type rotationDatagramSession struct {
	*rotationSession
	supported bool
	fail      bool
	datagrams *atomic.Int32
}

func (s *rotationDatagramSession) SupportsDatagrams() bool { return s.supported }
func (s *rotationDatagramSession) OpenDatagramPacketConnContext(context.Context, string, int) (net.Conn, error) {
	s.datagrams.Add(1)
	if s.fail {
		return nil, errors.New("injected datagram initialization failure")
	}
	s.opened <- s.slot
	return &rotationConn{ack: bytes.NewReader([]byte{0})}, nil
}
func TestPacketPoolDatagramFallbackKeepsSelection(t *testing.T) {
	for _, mode := range []string{"unsupported", "failed", "native"} {
		t.Run(mode, func(t *testing.T) {
			opened := make(chan int, 128)
			var datagrams atomic.Int32
			p := NewMultiSessionPool("quic", "unused:1", 4, func(_ context.Context, _ string, slot int) (Session, error) {
				return &rotationDatagramSession{rotationSession: &rotationSession{slot: slot, opened: opened}, supported: mode != "unsupported", fail: mode == "failed", datagrams: &datagrams}, nil
			})
			defer p.Close()
			for i := 0; i < 8; i++ {
				conn, err := p.OpenPacketStream("127.0.0.1", 1234)
				if err != nil {
					t.Fatal(err)
				}
				_ = conn.Close()
				if got, want := <-opened, (i+1)%4; got != want {
					t.Errorf("mode=%s slot=%d want=%d", mode, got, want)
				}
			}
			want := int32(8)
			if mode == "unsupported" {
				want = 0
			}
			if datagrams.Load() != want {
				t.Fatalf("datagram attempts=%d want=%d", datagrams.Load(), want)
			}
		})
	}
}
