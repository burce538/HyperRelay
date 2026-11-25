package smux

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

type v2BatchWireProbe struct {
	net.Conn
	largestWrite uint32
}

func (c *v2BatchWireProbe) Write(p []byte) (int, error) {
	if size := uint32(len(p)); size > atomic.LoadUint32(&c.largestWrite) {
		atomic.StoreUint32(&c.largestWrite, size)
	}
	return c.Conn.Write(p)
}

func TestV2BatchStaysWithinCredit(t *testing.T) {
	const window = 48 * 1024
	first, second := net.Pipe()
	defer first.Close()
	defer second.Close()
	wire := &v2BatchWireProbe{Conn: first}
	config := DefaultConfig()
	config.Version = 2
	config.KeepAliveDisabled = true
	config.MaxStreamBuffer = window
	client, err := Client(wire, config)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := Server(second, config)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sender, err := client.OpenStreamContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	server.SetDeadline(time.Now().Add(time.Second))
	receiver, err := server.AcceptStream()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.WriteContext(ctx, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(receiver, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	startup := time.Now().Add(time.Second)
	for got := atomic.LoadUint32(&sender.peerWindow); got != window; got = atomic.LoadUint32(&sender.peerWindow) {
		if time.Now().After(startup) {
			t.Fatalf("window update %d, want %d", got, window)
		}
		time.Sleep(time.Millisecond)
	}

	payload := make([]byte, window*2)
	for i := range payload {
		payload[i] = byte(i / 1024)
	}
	stallCtx, stop := context.WithTimeout(ctx, 180*time.Millisecond)
	defer stop()
	n, err := sender.WriteContext(stallCtx, payload)
	if n != window || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled write = (%d, %v), want (%d, %v)", n, err, window, context.DeadlineExceeded)
	}
	if got := atomic.LoadUint32(&wire.largestWrite); got != window+2*headerSize {
		t.Fatalf("largest transport write = %d, want %d bytes in one two-frame submission", got, window+2*headerSize)
	}
	if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, window)
	if _, err := io.ReadFull(receiver, got); err != nil || !bytes.Equal(got, payload[:window]) {
		t.Fatalf("read queued frames: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if n, err := sender.WriteContext(ctx, payload[window:]); n != window || err != nil {
			t.Errorf("resumed write = (%d, %v)", n, err)
		}
	}()
	if _, err := io.ReadFull(receiver, got); err != nil || !bytes.Equal(got, payload[window:]) {
		t.Errorf("read resumed frames: %v", err)
	}
	<-done
}
