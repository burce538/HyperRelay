package lifecycle

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestCloseQueueBoundsAndJoinsActualFinalizers(t *testing.T) {
	q := NewCloseQueue(2, 4, nil)
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	var active, peak atomic.Int64
	for i := 0; i < 4; i++ {
		if !q.TrySubmit(func() {
			n := active.Add(1)
			for p := peak.Load(); n > p; p = peak.Load() {
				if peak.CompareAndSwap(p, n) {
					break
				}
			}
			entered <- struct{}{}
			<-release
			active.Add(-1)
		}) {
			t.Fatal("early rejection")
		}
	}
	if q.TrySubmit(func() { t.Error("rejected finalizer executed") }) || q.Pending() != 4 {
		t.Fatal("queue did not enforce retained-work bound")
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("workers did not start")
		}
	}
	done := make(chan struct{})
	go func() { q.Wait(); close(done) }()
	select {
	case <-done:
		t.Fatal("Wait hid unreturned finalizers")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("workers did not join")
	}
	if peak.Load() > 2 || q.Pending() != 0 || q.TrySubmit(func() {}) {
		t.Fatal("worker limit or terminal state wrong")
	}
}
