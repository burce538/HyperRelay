package quic

import (
	"context"
	"errors"
	"github.com/quic-go/quic-go/internal/protocol"
	"github.com/quic-go/quic-go/internal/utils"
	"github.com/quic-go/quic-go/internal/wire"
	"github.com/quic-go/quic-go/nativebudget"
	"testing"
	"time"
)

func TestRF05NativePacketCapacityAndReferences(t *testing.T) {
	b := nativebudget.New(nil, int64(protocol.MaxPacketBufferSize)+512)
	p := getPacketBuffer(b)
	if p == nil || getPacketBuffer(b) != nil {
		t.Fatal("packet admission", b.Stats())
	}
	p.Split()
	p.Decrement()
	p.MaybeRelease()
	if b.Stats().Used == 0 {
		t.Fatal("coalesced owner refunded early")
	}
	p.Release()
	if b.Stats().Used != 0 || getLargePacketBuffer(b) != nil {
		t.Fatal("native packet owner", b.Stats())
	}
}
func TestRF05NativeFragmentsAndRetainedMapCapacity(t *testing.T) {
	for cycle := 0; cycle < 20; cycle++ {
		b := nativebudget.New(nil, 8<<10)
		s := newFrameSorter()
		s.budget = b
		frames := 0
		for i := 0; ; i++ {
			f := wire.NewStreamFrame(1, b)
			if f == nil {
				break
			}
			f.Data[0] = 42
			if err := s.Push(f.Data, protocol.ByteCount(i*2+1), f.PutBack); err != nil {
				f.PutBack()
				break
			}
			frames++
		}
		if frames < 8 || b.Stats().Used > b.Stats().Limit || b.Stats().Rejected == 0 {
			t.Fatal(frames, b.Stats())
		}
		s.Clear()
		if b.Stats().Used != 0 {
			t.Fatal("fragment owners retained", b.Stats())
		}
	}
	b := nativebudget.New(nil, 8192)
	s := newFrameSorter()
	s.budget = b
	f := wire.NewStreamFrame(1, b)
	s.Push(f.Data, 0, f.PutBack)
	_, _, done := s.Pop()
	if b.Stats().Used == 0 {
		t.Fatal("reader owner returned early")
	}
	done()
	if b.Stats().Used != 256 {
		t.Fatal("map capacity was refunded on Pop", b.Stats())
	}
	s.Clear()
	if b.Stats().Used != 0 {
		t.Fatal(b.Stats())
	}
}
func TestRF05NativeStreamSplitOwnership(t *testing.T) {
	b := nativebudget.New(nil, 2*(int64(protocol.MaxPacketBufferSize)+256))
	f := wire.GetStreamFrame(b)
	f.Data = f.Data[:1000]
	f.DataLenPresent = true
	other, split := f.MaybeSplitOffFrame(500, protocol.Version1)
	if !split || other == nil {
		t.Fatal("split")
	}
	f.PutBack()
	if b.Stats().Used == 0 {
		t.Fatal("split owner refunded early")
	}
	other.PutBack()
	if b.Stats().Used != 0 {
		t.Fatal(b.Stats())
	}
}
func TestRF05NativeDatagramAdmissionCopiesAndClose(t *testing.T) {
	b := nativebudget.New(nil, 512)
	q := newDatagramQueue(func() {}, nil, nil)
	q.budget = b
	data := make([]byte, 200)
	data[0] = 7
	if err := q.Add(&wire.DatagramFrame{Data: data}); err != nil {
		t.Fatal(err)
	}
	data[0] = 8
	if q.Peek().Data[0] != 7 || !errors.Is(q.Add(&wire.DatagramFrame{Data: data}), nativebudget.ErrCapacity) {
		t.Fatal("unowned copy or admission")
	}
	q.Pop()
	if b.Stats().Used != 0 {
		t.Fatal(b.Stats())
	}
	q.HandleDatagramFrame(&wire.DatagramFrame{Data: data})
	q.HandleDatagramFrame(&wire.DatagramFrame{Data: data})
	if len(q.rcvQueue) != 1 {
		t.Fatal("receive budget bypass")
	}
	got, err := q.Receive(context.Background())
	if err != nil || got[0] != 8 || b.Stats().Used != 0 {
		t.Fatal(err, b.Stats())
	}
	q.Add(&wire.DatagramFrame{Data: data})
	q.CloseWithError(context.Canceled)
	q.CloseWithError(context.Canceled)
	q.HandleDatagramFrame(&wire.DatagramFrame{Data: data})
	if b.Stats().Used != 0 || !errors.Is(q.Add(&wire.DatagramFrame{Data: data}), context.Canceled) {
		t.Fatal("close owner", b.Stats())
	}
}
func TestRF05NativeClosedCIDExpiryAndExplicitClose(t *testing.T) {
	b := nativebudget.New(nil, 8192)
	transport := &Transport{NativeMemoryBudget: b, handlers: make(map[protocol.ConnectionID]packetHandler), logger: utils.DefaultLogger, closeQueue: make(chan closePacket, 4)}
	h := (*packetHandlerMap)(transport)
	id := protocol.ParseConnectionID([]byte{1, 2, 3, 4})
	for i := 0; i < 100; i++ {
		h.ReplaceWithClosed([]protocol.ConnectionID{id}, make([]byte, 1400), time.Second)
		handler := h.handlers[id]
		if handler == nil || b.Stats().Used == 0 {
			t.Fatal("tombstone missing charge")
		}
		handler.destroy(nil)
		if b.Stats().Used != 0 || len(h.handlers) != 0 {
			t.Fatal("closed CID retained", b.Stats())
		}
	}
	h.ReplaceWithClosed([]protocol.ConnectionID{id}, nil, 10*time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for b.Stats().Used != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if b.Stats().Used != 0 {
		t.Fatal("expiry owner", b.Stats())
	}
}
