package forwarder

import (
	"testing"
	"time"
)

var rf09ClockValue int64

// Component evidence only; never convert these timings to network PPS.
func BenchmarkRF09ClockRead(b *testing.B) {
	b.Run("now_unix", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rf09ClockValue = time.Now().UnixNano()
		}
	})
	stamp := time.Now()
	b.Run("captured_unix", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rf09ClockValue = stamp.UnixNano()
		}
	})
	b.Run("since", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rf09ClockValue = int64(time.Since(stamp))
		}
	})
}
