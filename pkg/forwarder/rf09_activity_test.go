package forwarder

import (
	"testing"
	"time"
)

func TestRF09PacketActivityReusesCapturedArrival(t *testing.T) {
	s := &UDPSession{}
	arrival := time.Now().Add(-time.Millisecond)
	s.lastActive.Store(packetStamp(arrival.Add(-time.Second)))
	s.packetActivity(packetStamp(arrival))
	if got := s.lastActive.Load(); got != packetStamp(arrival) {
		t.Fatal("did not retain arrival stamp", got)
	}
	table := udpSessionTable{}
	key := clientKey{port: 1}
	shard := table.shard(key)
	shard.sessions = map[clientKey]*UDPSession{key: s}
	if n := len(table.detach(arrival.Add(59*time.Second), time.Minute, false)); n != 0 {
		t.Fatal("active session reaped early")
	}
	if n := len(table.detach(arrival.Add(61*time.Second), time.Minute, false)); n != 1 {
		t.Fatal("idle session retained")
	}
}
func TestRF09PacketActivityDoesNotBackdateLaterReturnOrStickToFutureClock(t *testing.T) {
	s := &UDPSession{}
	arrival := time.Now().Add(-time.Second)
	later := arrival.Add(500 * time.Millisecond)
	s.lastActive.Store(packetStamp(later))
	s.packetActivity(packetStamp(arrival))
	if s.lastActive.Load() < packetStamp(later) {
		t.Fatal("arrival overwrote later return activity")
	}

	// Stale callbacks must never regress activity after a newer return.
	before := s.lastActive.Load()
	s.packetActivity(packetStamp(arrival.Add(-time.Hour)))
	if s.lastActive.Load() != before {
		t.Fatal("stale activity regressed")
	}
}
