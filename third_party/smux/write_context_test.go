package smux

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type queuedWriteGate struct {
	net.Conn
	blocked atomic.Bool
	entered chan struct{}
	release chan struct{}
	stop    chan struct{}
	once    sync.Once
}

func (c *queuedWriteGate) Write(b []byte) (int, error) {
	if c.blocked.Load() {
		select {
		case c.entered <- struct{}{}:
		default:
		}
		select {
		case <-c.release:
		case <-c.stop:
			return 0, net.ErrClosed
		}
	}
	return c.Conn.Write(b)
}
func (c *queuedWriteGate) Close() error {
	c.once.Do(func() { close(c.stop); c.Conn.Close() })
	return nil
}

func TestCanceledQueuedWriteOwnsPayloadUntilTransportCompletes(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(string(rune('0'+version)), func(t *testing.T) {
			left, right := net.Pipe()
			gate := &queuedWriteGate{Conn: left, entered: make(chan struct{}, 1), release: make(chan struct{}), stop: make(chan struct{})}
			cfg := DefaultConfig()
			cfg.Version = version
			cfg.KeepAliveDisabled = true
			client, err := Client(gate, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			server, err := Server(right, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			first, err := client.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			firstPeer, err := server.AcceptStream()
			if err != nil {
				t.Fatal(err)
			}
			second, err := client.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			secondPeer, err := server.AcceptStream()
			if err != nil {
				t.Fatal(err)
			}
			gate.blocked.Store(true)
			firstDone := make(chan error, 1)
			go func() { _, err := first.Write([]byte("hold")); firstDone <- err }()
			select {
			case <-gate.entered:
			case <-time.After(time.Second):
				t.Fatal("transport did not block")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			payload := []byte("original")
			if version == 1 {
				payload = bytes.Repeat(payload, 8192) // one two-frame batch
			}
			original := append([]byte(nil), payload...)
			secondDone := make(chan error, 1)
			go func() { _, err := second.WriteContext(ctx, payload); secondDone <- err }()
			deadline := time.Now().Add(time.Second)
			for client.sq.Len()+len(client.shaper) == 0 {
				if time.Now().After(deadline) {
					t.Fatal("write did not queue")
				}
				time.Sleep(time.Millisecond)
			}
			cancel()
			select {
			case err := <-secondDone:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("queued write ignored cancellation")
			}
			for i := range payload {
				payload[i] = '!'
			}
			gate.blocked.Store(false)
			close(gate.release)
			firstPeer.SetReadDeadline(time.Now().Add(time.Second))
			var held [4]byte
			if _, err := io.ReadFull(firstPeer, held[:]); err != nil {
				t.Fatal(err)
			}
			secondPeer.SetReadDeadline(time.Now().Add(time.Second))
			received := make([]byte, len(payload))
			if _, err := io.ReadFull(secondPeer, received); err != nil || !bytes.Equal(received, original) {
				t.Fatalf("canceled caller buffer reused by transport: bytes=%d err=%v", len(received), err)
			}
			if err := <-firstDone; err != nil {
				t.Fatal(err)
			}
			if client.IsUnusable() {
				t.Fatal("canceling one write destroyed healthy shared session")
			}
		})
	}
}
