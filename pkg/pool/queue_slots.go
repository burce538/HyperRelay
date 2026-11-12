package pool

import "sync/atomic"

// QueueSlots includes unpublished producer reservations. A reservation is
// returned by its producer on failure, or by the consumer after dequeue.
// Closing the queue never resets this counter underneath a live producer.
type QueueSlots struct{ used atomic.Int64 }

func (q *QueueSlots) TryAcquire(limit int) bool {
	for n := q.used.Load(); n < int64(limit); n = q.used.Load() {
		if q.used.CompareAndSwap(n, n+1) {
			return true
		}
	}
	return false
}
func (q *QueueSlots) Release() {
	if q.used.Add(-1) < 0 {
		panic("negative packet queue reservations")
	}
}
func (q *QueueSlots) Used() int64 { return q.used.Load() }
