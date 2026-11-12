package quic

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go/internal/wire"
)

func fullDatagramQueue(t *testing.T) *datagramQueue {
	t.Helper()
	q := newDatagramQueue(func() {}, nil, nil)
	t.Cleanup(func() { q.CloseWithError(context.Canceled) })
	for i := 0; i < maxDatagramSendQueueLen; i++ {
		if err := q.Add(&wire.DatagramFrame{Data: []byte{byte(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	return q
}

func TestDatagramQueueContextCancelsAllWaitersWithoutAdmission(t *testing.T) {
	q := fullDatagramQueue(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	started := make(chan struct{}, 32)
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started <- struct{}{}
			errs <- q.addPartsContext(ctx, true, []byte{0, 0, 0, 7}, []byte("cancelled"))
		}()
	}
	for i := 0; i < 32; i++ {
		<-started
	}
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Cancelled queue waiters did not return")
	}
	for i := 0; i < 32; i++ {
		if err := <-errs; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if q.sendQueue.Len() != maxDatagramSendQueueLen {
		t.Fatal("Cancelled submission changed queued data")
	}
	for i := 0; i < maxDatagramSendQueueLen; i++ {
		if f := q.Peek(); len(f.Data) != 1 || f.Data[0] != byte(i) {
			t.Fatal("Queued frame order/content changed")
		}
		q.Pop()
	}
	if q.Peek() != nil {
		t.Fatal("Cancelled frame was admitted later")
	}
}

func TestDatagramQueueOwnsPrefixAndPayload(t *testing.T) {
	q := newDatagramQueue(func() {}, nil, nil)
	t.Cleanup(func() { q.CloseWithError(context.Canceled) })
	prefix, payload := []byte{0, 0, 0, 7}, []byte("data")
	if err := q.addPartsContext(context.Background(), true, prefix, payload); err != nil {
		t.Fatal(err)
	}
	clear(prefix)
	clear(payload)
	if f := q.Peek(); f == nil || !f.DataLenPresent || !bytes.Equal(f.Data, []byte("\x00\x00\x00\x07data")) {
		t.Fatalf("Unexpected queued frame: %#v", f)
	}
	q.Pop()
}

func TestDatagramQueueContextDeadlineAndLegacyAdmission(t *testing.T) {
	q := fullDatagramQueue(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := q.AddContext(ctx, &wire.DatagramFrame{Data: []byte("late")}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- q.Add(&wire.DatagramFrame{Data: []byte("legacy")}) }()
	select {
	case <-done:
		t.Fatal("Legacy API did not retain blocking admission")
	case <-time.After(20 * time.Millisecond):
	}
	q.Pop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Legacy admission did not resume")
	}
	if q.sendQueue.Len() != maxDatagramSendQueueLen {
		t.Fatal("Queue bound changed")
	}
}

func TestDatagramQueueAlreadyCancelledDoesNotEnqueue(t *testing.T) {
	q := newDatagramQueue(func() { t.Fatal("Cancelled frame scheduled sending") }, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.AddContext(ctx, &wire.DatagramFrame{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if q.Peek() != nil {
		t.Fatal("Cancelled frame enqueued into an empty queue")
	}
}

func TestCancelledDatagramWaiterHandsFreeSpaceToLiveChannel(t *testing.T) {
	q := fullDatagramQueue(t)
	live, cancelLive := context.WithCancel(context.Background())
	defer cancelLive()
	done := make(chan error, 1)
	go func() { done <- q.AddContext(live, &wire.DatagramFrame{Data: []byte("healthy")}) }()
	time.Sleep(10 * time.Millisecond)
	// State after a cancelled waiter consumed Pop's single notification:
	// there is room, while a second channel is still waiting for notification.
	q.sendMx.Lock()
	_ = q.sendQueue.PopFront()
	q.sendMx.Unlock()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.AddContext(cancelled, &wire.DatagramFrame{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("A healthy channel slept while queue space was available")
	}
}
