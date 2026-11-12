package forwarder

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRF08ObservedWaitReturnsFinalAdmissionClock(t *testing.T) {
	start := time.Now()
	checked, e := waitUDPPacketObserved(context.Background(), nil, 1200, start.Add(time.Second))
	if e != nil || checked.Before(start) || checked.After(time.Now()) {
		t.Fatal(checked, e)
	}
	if _, e := waitUDPPacketObserved(context.Background(), nil, 1200, start.Add(-time.Second)); !errors.Is(e, errUDPPacketExpired) {
		t.Fatal("expired packet admitted", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := waitUDPPacketObserved(ctx, nil, 1200, start.Add(time.Second)); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	limited := NewRulePolicy(0, 0, 1, nil)
	if _, e := waitUDPPacketObserved(context.Background(), limited, 1<<20, time.Now().Add(5*time.Millisecond)); !errors.Is(e, errUDPPacketExpired) {
		t.Fatal("limited packet outlived deadline", e)
	}
}
