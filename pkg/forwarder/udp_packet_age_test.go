package forwarder

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func waitUDPState(t *testing.T, f *UDPForwarder, timeout time.Duration, ready func(UDPStats) bool) {
	t.Helper()
	end := time.Now().Add(timeout)
	for !ready(f.Stats()) {
		if time.Now().After(end) {
			t.Fatalf("UDP state did not converge: %+v", f.Stats())
		}
		time.Sleep(time.Millisecond)
	}
}

// This exercises the production five-second default, not a test-only TTL.
func TestUDPPacketAgeDeadlineReleasesRateWaitWithoutRetiringSession(t *testing.T) {
	target := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
	policy := NewRulePolicy(0, 0, 1, nil)
	if err := policy.WaitN(context.Background(), policy.bandwidth.BurstBytes()); err != nil {
		t.Fatal(err)
	}
	f.SetRulePolicy(policy, NewLoadBalancer("round", []string{target.LocalAddr().String()}))
	var billed atomic.Uint64
	if err := f.Start(func(_ uint, n uint64) { billed.Add(n) }); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := udpPolicyClient(t, f, "127.0.0.1")
	if _, err := c.Write(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	waitUDPState(t, f, time.Second, func(s UDPStats) bool { return s.ReceivedPackets == 1 && s.Pending == 0 })
	waitUDPState(t, f, 5500*time.Millisecond, func(s UDPStats) bool { return s.QueuedBufferBytes == 0 && s.ExpiredDrops == 1 })
	s := f.Stats()
	if s.PacketMaxWaitMS != 5000 || s.ExpiredDrops != 1 || s.Sessions != 1 || s.ForwardedPackets != 0 || s.WriteErrors != 0 || billed.Load() != 0 {
		t.Fatalf("packet expiry retired a healthy session, forwarded or billed data: %+v billed=%d", s, billed.Load())
	}
}

func TestUDPPacketAgeDropsDataQueuedWhileDialingButKeepsFreshData(t *testing.T) {
	left, peer := net.Pipe()
	defer peer.Close()
	gate := make(chan struct{})
	f, _ := NewUDPForwarderWithDialer(1, 0, "test:1", func(ctx context.Context, _, _ string) (net.Conn, error) {
		select {
		case <-gate:
			return left, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	var billed atomic.Uint64
	if err := f.Start(func(_ uint, n uint64) { billed.Add(n) }); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := udpPolicyClient(t, f, "127.0.0.1")
	c.Write([]byte("stale"))
	waitUDPState(t, f, time.Second, func(s UDPStats) bool { return s.Pending == 1 && s.QueuedPackets == 1 })
	time.Sleep(5100 * time.Millisecond)
	close(gate)
	peer.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	var b [16]byte
	if n, err := peer.Read(b[:]); err == nil || n != 0 {
		t.Fatalf("stale packet escaped after dialing: %q %v", b[:n], err)
	}
	if billed.Load() != 0 {
		t.Fatal("expired queued packet was billed")
	}
	if f.Stats().ExpiredDrops != 1 {
		t.Fatal("expired queued packet was not counted")
	}
	c.Write([]byte("fresh"))
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := io.ReadFull(peer, b[:5]); err != nil || string(b[:5]) != "fresh" {
		t.Fatalf("healthy established session did not accept fresh data: %q %v", b[:5], err)
	}
	waitUDPState(t, f, time.Second, func(s UDPStats) bool { return s.QueuedBufferBytes == 0 && s.ForwardedPackets == 1 })
	if billed.Load() != 5 || f.Stats().WriteErrors != 0 {
		t.Fatalf("expired packet contaminated accounting or failover: billed=%d %+v", billed.Load(), f.Stats())
	}
}

func TestUDPPacketAgeExpiresReturnWaitWithoutBillingOrPoisoningTarget(t *testing.T) {
	target := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
	policy := NewRulePolicy(0, 0, 1, nil)
	// Exactly the request fits; echo tokens would require 100 seconds.
	if err := policy.WaitN(context.Background(), policy.bandwidth.BurstBytes()-100); err != nil {
		t.Fatal(err)
	}
	f.SetRulePolicy(policy, NewLoadBalancer("round", []string{target.LocalAddr().String()}))
	var billed atomic.Uint64
	if err := f.Start(func(_ uint, n uint64) { billed.Add(n) }); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := udpPolicyClient(t, f, "127.0.0.1")
	c.Write(make([]byte, 100))
	waitUDPState(t, f, time.Second, func(s UDPStats) bool { return s.ReturnExpiredDrops == 1 && s.ForwardedPackets == 1 })
	if billed.Load() != 100 || f.Stats().WriteErrors != 0 || f.Stats().Sessions != 1 {
		t.Fatalf("expired return was billed or retired a healthy session: billed=%d %+v", billed.Load(), f.Stats())
	}
	if atomic.LoadInt64(&f.lb.udpFailedUntil[0]) != 0 {
		t.Fatal("intentional expiry poisoned backend health")
	}
	// A zero-byte datagram requires no tokens; the same logical session works.
	c.SetDeadline(time.Now().Add(time.Second))
	c.Write(nil)
	var b [8]byte
	if n, err := c.Read(b[:]); err != nil || n != 0 {
		t.Fatalf("expiry broke subsequent empty datagram: n=%d error=%v", n, err)
	}
}

func TestUDPPacketAgePolicyDeadlineIsSharedAndCancellationIsDistinct(t *testing.T) {
	parent, child := NewRulePolicy(0, 0, 1000, nil), NewRulePolicy(0, 0, 1, nil)
	child.parent = parent
	parent.WaitN(context.Background(), parent.bandwidth.BurstBytes())
	child.bandwidth.WaitN(context.Background(), child.bandwidth.BurstBytes())
	start := time.Now()
	if err := waitUDPPacket(context.Background(), child, 30, start.Add(80*time.Millisecond)); !errors.Is(err, errUDPPacketExpired) {
		t.Fatalf("parent+child policy escaped one packet deadline: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("token deadline was not bounded")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitUDPPacket(cancelled, nil, 1, time.Now().Add(time.Second)); !errors.Is(err, context.Canceled) {
		t.Fatalf("session cancellation misclassified as expiry: %v", err)
	}
	if err := waitUDPPacket(context.Background(), nil, 1, time.Now().Add(-time.Second)); !errors.Is(err, errUDPPacketExpired) {
		t.Fatalf("unlimited stale packet escaped expiry: %v", err)
	}
	end := time.Now().Add(time.Second)
	if n := testing.AllocsPerRun(100, func() {
		if err := waitUDPPacket(context.Background(), nil, 1, end); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("unlimited policy created a per-packet timer/context: %v allocations", n)
	}
}
