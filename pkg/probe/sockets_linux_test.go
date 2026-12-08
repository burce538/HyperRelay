package probe

import "testing"

func TestSocketCountsKeepsZeroAndIgnoresTimeWait(t *testing.T) {
	tcp4, udp4 := socketCounts("sockets: used 21\nTCP: inuse 7 orphan 0 tw 123 alloc 103 mem 0\nUDP: inuse 0 mem 0\n", "TCP:", "UDP:")
	tcp6, udp6 := socketCounts("TCP6: inuse 5\nUDP6: inuse 3\nRAW6: inuse 15\n", "TCP6:", "UDP6:")
	if tcp4 == nil || udp4 == nil || *udp4 != 0 {
		t.Fatalf("expected a measured IPv4 zero, got tcp=%v udp=%v", tcp4, udp4)
	}
	if tcp, udp := addSocketCounts(tcp4, tcp6), addSocketCounts(udp4, udp6); tcp == nil || udp == nil || *tcp != 12 || *udp != 3 {
		t.Fatalf("unexpected combined counters: tcp=%v udp=%v", tcp, udp)
	}
	invalidTCP, missingUDP := socketCounts("TCP6: inuse -1\n", "TCP6:", "UDP6:")
	if addSocketCounts(tcp4, invalidTCP) != nil || addSocketCounts(udp4, missingUDP) != nil {
		t.Fatal("partial measurements must remain unavailable")
	}
}
