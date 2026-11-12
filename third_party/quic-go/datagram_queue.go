package quic

import (
	"context"
	"sync"

	"github.com/quic-go/quic-go/internal/utils"
	"github.com/quic-go/quic-go/internal/utils/ringbuffer"
	"github.com/quic-go/quic-go/internal/wire"
	"github.com/quic-go/quic-go/nativebudget"
	"github.com/quic-go/quic-go/qlog"
	"github.com/quic-go/quic-go/qlogwriter"
)

const (
	maxDatagramSendQueueLen = 32
	maxDatagramRcvQueueLen  = 128
)

type datagramQueue struct {
	budget       *nativebudget.Budget
	sendBytes    map[*wire.DatagramFrame]int64
	receiveBytes int64
	once         sync.Once
	sendMx       sync.Mutex
	sendQueue    ringbuffer.RingBuffer[*wire.DatagramFrame]
	sent         chan struct{} // used to notify Add that a datagram was dequeued

	rcvMx    sync.Mutex
	rcvQueue [][]byte
	rcvd     chan struct{} // used to notify Receive that a new datagram was received

	closeErr error
	closed   chan struct{}

	hasData func()

	logger  utils.Logger
	qlogger qlogwriter.Recorder
}

func newDatagramQueue(hasData func(), logger utils.Logger, qlogger qlogwriter.Recorder) *datagramQueue {
	return &datagramQueue{
		sendBytes: make(map[*wire.DatagramFrame]int64),
		hasData:   hasData,
		rcvd:      make(chan struct{}, 1),
		sent:      make(chan struct{}, 1),
		closed:    make(chan struct{}),
		logger:    logger,
		qlogger:   qlogger,
	}
}

// Add queues a new DATAGRAM frame for sending.
// Up to 32 DATAGRAM frames will be queued.
// Once that limit is reached, Add blocks until the queue size has reduced.
func (h *datagramQueue) Add(f *wire.DatagramFrame) error {
	return h.AddContext(context.Background(), f)
}

// AddContext cancels queue admission, never a frame already admitted for sending.
func (h *datagramQueue) AddContext(ctx context.Context, f *wire.DatagramFrame) error {
	return h.addPartsContext(ctx, f.DataLenPresent, nil, f.Data)
}

func (h *datagramQueue) addPartsContext(ctx context.Context, dataLenPresent bool, prefix, payload []byte) error {
	h.sendMx.Lock()

	for {
		// don't queue frames after the connection is closed
		select {
		case <-h.closed:
			h.sendMx.Unlock()
			return h.closeErr
		case <-ctx.Done():
			// A cancelled waiter may have consumed the only space notification.
			// Hand it on so another channel cannot sleep with free queue slots.
			if h.sendQueue.Len() < maxDatagramSendQueueLen {
				select {
				case h.sent <- struct{}{}:
				default:
				}
			}
			h.sendMx.Unlock()
			return ctx.Err()
		default:
		}

		if h.sendQueue.Len() < maxDatagramSendQueueLen {
			size := len(prefix) + len(payload)
			cost := int64(size) + 128
			if !nativebudget.Parent(h.budget).TryAcquire(cost) {
				h.sendMx.Unlock()
				return nativebudget.ErrCapacity
			}
			data := make([]byte, size)
			copy(data, prefix)
			copy(data[len(prefix):], payload)
			nativebudget.BumpClass(nativebudget.Datagram, cost)
			clone := &wire.DatagramFrame{DataLenPresent: dataLenPresent, Data: data}
			h.sendBytes[clone] = cost
			h.sendQueue.PushBack(clone)
			h.sendMx.Unlock()
			h.hasData()
			return nil
		}
		select {
		case <-h.sent: // drain any stale notification, so we don't wake up immediately below
		default:
		}
		h.sendMx.Unlock()
		// The queue is full. Wait until a frame is dequeued.
		select {
		case <-h.closed:
			return h.closeErr
		case <-ctx.Done():
			return ctx.Err()
		case <-h.sent:
		}
		h.sendMx.Lock()
	}
}

// Peek gets the next DATAGRAM frame for sending.
// If actually sent out, Pop needs to be called before the next call to Peek.
func (h *datagramQueue) Peek() *wire.DatagramFrame {
	h.sendMx.Lock()
	defer h.sendMx.Unlock()
	if h.sendQueue.Empty() {
		return nil
	}
	return h.sendQueue.PeekFront()
}

func (h *datagramQueue) Pop() {
	h.sendMx.Lock()
	defer h.sendMx.Unlock()
	f := h.sendQueue.PopFront()
	nativebudget.Parent(h.budget).Release(h.sendBytes[f])
	nativebudget.BumpClass(nativebudget.Datagram, -h.sendBytes[f])
	delete(h.sendBytes, f)
	select {
	case h.sent <- struct{}{}:
	default:
	}
}

// HandleDatagramFrame handles a received DATAGRAM frame.
func (h *datagramQueue) HandleDatagramFrame(f *wire.DatagramFrame) {
	var queued bool
	h.rcvMx.Lock()
	select {
	case <-h.closed:
		h.rcvMx.Unlock()
		return
	default:
	}
	cost := int64(len(f.Data)) + 64
	if len(h.rcvQueue) < maxDatagramRcvQueueLen && nativebudget.Parent(h.budget).TryAcquire(cost) {
		data := make([]byte, len(f.Data))
		copy(data, f.Data)
		h.receiveBytes += cost
		nativebudget.BumpClass(nativebudget.Datagram, cost)
		h.rcvQueue = append(h.rcvQueue, data)
		queued = true
		select {
		case h.rcvd <- struct{}{}:
		default:
		}
	}
	h.rcvMx.Unlock()

	if !queued {
		if h.logger != nil && h.logger.Debug() {
			h.logger.Debugf("Discarding received DATAGRAM frame (%d bytes payload)", len(f.Data))
		}
		if h.qlogger != nil {
			h.qlogger.RecordEvent(qlog.DatagramDropped{
				Direction: qlog.DirectionReceiving,
				Raw:       qlog.RawInfo{Length: len(f.Data)},
				Trigger:   "buffer_full",
			})
		}
	}
}

// Receive gets a received DATAGRAM frame.
func (h *datagramQueue) Receive(ctx context.Context) ([]byte, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	for {
		h.rcvMx.Lock()
		if len(h.rcvQueue) > 0 {
			data := h.rcvQueue[0]
			h.rcvQueue[0] = nil
			h.rcvQueue = h.rcvQueue[1:]
			cost := int64(len(data)) + 64
			h.receiveBytes -= cost
			nativebudget.Parent(h.budget).Release(cost)
			nativebudget.BumpClass(nativebudget.Datagram, -cost)
			h.rcvMx.Unlock()
			return data, nil
		}
		h.rcvMx.Unlock()
		select {
		case <-h.rcvd:
			continue
		case <-h.closed:
			return nil, h.closeErr
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}

func (h *datagramQueue) CloseWithError(e error) {
	h.once.Do(func() {
		h.sendMx.Lock()
		h.rcvMx.Lock()
		h.closeErr = e
		close(h.closed)
		for _, n := range h.sendBytes {
			nativebudget.Parent(h.budget).Release(n)
			nativebudget.BumpClass(nativebudget.Datagram, -n)
		}
		clear(h.sendBytes)
		h.sendQueue = ringbuffer.RingBuffer[*wire.DatagramFrame]{}
		nativebudget.Parent(h.budget).Release(h.receiveBytes)
		nativebudget.BumpClass(nativebudget.Datagram, -h.receiveBytes)
		h.receiveBytes = 0
		h.rcvQueue = nil
		h.rcvMx.Unlock()
		h.sendMx.Unlock()
	})
}
