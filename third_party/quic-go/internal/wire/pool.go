package wire

import (
	"github.com/quic-go/quic-go/nativebudget"
	"sync"

	"github.com/quic-go/quic-go/internal/protocol"
)

var pool sync.Pool

func init() {
	pool.New = func() any {
		return &StreamFrame{
			Data:     make([]byte, 0, protocol.MaxPacketBufferSize),
			fromPool: true,
		}
	}
}

func GetStreamFrame(budgets ...*nativebudget.Budget) *StreamFrame {
	var budget *nativebudget.Budget
	if len(budgets) > 0 {
		budget = budgets[0]
	}
	var claim nativebudget.Claim
	if !claim.AcquireKind(budget, int64(protocol.MaxPacketBufferSize)+256, nativebudget.StreamFrame) {
		return nil
	}
	f := pool.Get().(*StreamFrame)
	f.memory = claim
	return f
}

// NewStreamFrame owns an exact-sized copy (including metadata) instead of a pooled buffer.
func NewStreamFrame(size int, budget *nativebudget.Budget) *StreamFrame {
	var claim nativebudget.Claim
	if !claim.AcquireKind(budget, int64(size)+256, nativebudget.StreamFrame) {
		return nil
	}
	return &StreamFrame{Data: make([]byte, size), memory: claim}
}

func putStreamFrame(f *StreamFrame) {
	f.memory.Release()
	if !f.fromPool {
		return
	}
	if protocol.ByteCount(cap(f.Data)) != protocol.MaxPacketBufferSize {
		panic("wire.PutStreamFrame called with packet of wrong size!")
	}
	pool.Put(f)
}
