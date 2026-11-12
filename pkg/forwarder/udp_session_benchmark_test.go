package forwarder

import (
	"net"
	"sync/atomic"
	"testing"
)

// These two fixture helpers change with the index implementation; the measured
// parallel lookup workload stays the same across the RF04b/RF04c binaries.
func rf04BenchmarkInsert(f *UDPForwarder, key clientKey, session *UDPSession) {
	testStoreUDPSession(f.PacketEngine, key, session)
}
func rf04BenchmarkLookup(f *UDPForwarder, key clientKey) *UDPSession {
	return f.sessionTable.lookup(key)
}

func BenchmarkRF04SessionLookup(b *testing.B) {
	for _, count := range []int{1, 256} {
		name := "one-source"
		if count > 1 {
			name = "many-sources"
		}
		b.Run(name, func(b *testing.B) {
			f, _ := NewUDPForwarder(1, 0, "unused:1")
			defer f.Close()
			keys := make([]clientKey, count)
			for i := range keys {
				keys[i] = getClientKey(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 10000 + i})
				rf04BenchmarkInsert(f, keys[i], &UDPSession{sendQueue: make(chan queuedPacket, 1)})
			}
			var worker atomic.Uint64
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := int(worker.Add(1))
				for pb.Next() {
					if rf04BenchmarkLookup(f, keys[i%len(keys)]) == nil {
						b.Error("session disappeared")
					}
					i++
				}
			})
		})
	}
}
