package smux

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestOpenStreamContextCancelsBlockedSYN(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	client, err := Client(left, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := client.OpenStreamContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context timeout, got %v", err)
	}
	if time.Since(start) > 500*time.Millisecond || client.NumStreams() != 0 || client.IsClosed() {
		t.Fatal("timeout leaked local stream or closed physical session")
	}
}
