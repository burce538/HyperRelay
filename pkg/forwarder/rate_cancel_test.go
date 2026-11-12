package forwarder

import (
	"context"
	"net"
	"testing"
	"time"

	"hyperrelay/pkg/limiter"
)

func TestRateLimitedCloseCancelsTokenWait(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	limit := limiter.NewBandwidthLimiter(125000)
	if err := limit.WaitN(context.Background(), limit.BurstBytes()); err != nil {
		t.Fatal(err)
	}
	conn := NewRateLimitedConn(left, limit)
	done := make(chan error, 1)
	go func() { _, err := conn.Write(make([]byte, 1024*1024)); done <- err }()
	time.Sleep(10 * time.Millisecond)
	conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled token wait succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("token wait survived connection close")
	}
}
