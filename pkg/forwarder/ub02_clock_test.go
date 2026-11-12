package forwarder

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUB02MonotonicExpiryAndActivity(t *testing.T) {
	now := packetNow()
	d := now + int64(20*time.Millisecond)
	checked, e := waitUDPPacketAt(context.Background(), nil, false, 1, d)
	if e != nil || checked < now || packetTime(checked).Sub(packetTime(now)) != time.Duration(checked-now) {
		t.Fatal(checked, e)
	}
	time.Sleep(25 * time.Millisecond)
	if _, e = waitUDPPacketAt(context.Background(), nil, false, 1, d); !errors.Is(e, errUDPPacketExpired) {
		t.Fatal(e)
	}
	var s UDPSession
	s.packetActivity(100)
	s.packetActivity(99)
	if s.lastActive.Load() != 100 {
		t.Fatal("activity regressed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = waitUDPPacketAt(ctx, nil, false, 1, packetNow()+int64(time.Second)); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	p := NewRulePolicy(0, 0, 1, nil)
	if !hasPacketLimit(p) {
		t.Fatal("rate limit not captured")
	}
	if _, e = waitUDPPacketAt(context.Background(), p, true, 1<<20, packetNow()+int64(time.Millisecond)); !errors.Is(e, errUDPPacketExpired) {
		t.Fatal(e)
	}
}
