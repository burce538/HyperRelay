package limiter

import (
	"context"
	"testing"
	"time"
)

func TestBandwidthUsesBytesPerSecondAtLowAndHighRates(t *testing.T) {
	for _, bytes := range []int64{1, 12500, 125000, 50000000} {
		limit := NewBandwidthLimiter(bytes)
		if limit.BytesPerSecond() != bytes {
			t.Fatalf("rate %d interpreted as %d", bytes, limit.BytesPerSecond())
		}
		if limit.BurstBytes() < 64*1024 || limit.BurstBytes() > 4*1024*1024 {
			t.Fatalf("unexpected burst %d", limit.BurstBytes())
		}
	}
	limit := NewBandwidthLimiter(12500) // The UI stores 0.1 Mbps as 12,500 B/s.
	if err := limit.WaitN(context.Background(), limit.BurstBytes()); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := limit.WaitN(context.Background(), 1250); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < 75*time.Millisecond || elapsed > time.Second {
		t.Fatalf("0.1 Mbps shaping took %v", elapsed)
	}
}
