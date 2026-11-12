// Package lifecycle contains bounded ownership helpers for slow finalizers.
package lifecycle

import (
	"sync"
	"sync/atomic"
)

// CloseQueue never substitutes a timeout for physical resource release. A full
// queue rejects new work; its owner must retain the resource and deny admission.
// Jobs must not call Wait on their own queue.
type CloseQueue struct {
	mu      sync.Mutex
	once    sync.Once
	jobs    chan func()
	workers int
	wg      sync.WaitGroup
	pending atomic.Int64
	closed  bool
	notify  func()
}

func NewCloseQueue(workers, limit int, notify func()) *CloseQueue {
	if workers < 1 || limit < workers {
		panic("invalid close queue bounds")
	}
	return &CloseQueue{jobs: make(chan func(), limit), workers: workers, notify: notify}
}
func (q *CloseQueue) TrySubmit(job func()) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.pending.Load() >= int64(cap(q.jobs)) {
		return false
	}
	q.pending.Add(1)
	q.once.Do(func() {
		for i := 0; i < q.workers; i++ {
			q.wg.Add(1)
			go func() {
				defer q.wg.Done()
				for job := range q.jobs {
					job()
					q.pending.Add(-1)
					if q.notify != nil {
						q.notify()
					}
				}
			}()
		}
	})
	q.jobs <- job
	return true
}
func (q *CloseQueue) Pending() int { return int(q.pending.Load()) }
func (q *CloseQueue) Wait() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.jobs)
	}
	q.mu.Unlock()
	q.wg.Wait()
}
