package smux

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestFollowupPrimeBlockedWriteCanBeCanceled(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	cfg := DefaultConfig()
	cfg.KeepAliveDisabled = true
	s, err := Client(a, cfg)
	if err != nil {
		a.Close()
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	// The peer deliberately never reads. Cancel must unblock the establishing
	// caller, whose Close then joins the blocked physical writer.
	if err := s.PrimeContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("prime error = %v, want deadline exceeded", err)
	}
}
