package smux

import (
	"encoding/binary"
	"github.com/quic-go/quic-go/nativebudget"
	"net"
	"testing"
	"time"
)

func TestRF05NativeSmallFramesAndRingCapacity(t *testing.T) {
	for cycle := 0; cycle < 20; cycle++ {
		b := nativebudget.New(nil, 8<<10)
		sess := &Session{budget: b, config: DefaultConfig()}
		s := newStream(1, 32768, sess)
		if s == nil {
			t.Fatal("fixture")
		}
		frames := 0
		for {
			p := s.allocator.Get(1)
			if p == nil {
				break
			}
			if !s.pushBytes(p) {
				s.allocator.Put(p)
				break
			}
			frames++
		}
		if frames < 8 || b.Stats().Rejected == 0 || b.Stats().Used > b.Stats().Limit {
			t.Fatal(frames, b.Stats())
		}
		s.recycleTokens()
		if b.Stats().Used != 0 {
			t.Fatal("ring/frame owners retained", b.Stats())
		}
	}
}
func TestRF05NativeRoundedAllocatorRejectsBeforeGet(t *testing.T) {
	b := nativebudget.New(nil, 65536+24)
	a := boundedAllocator(b)
	p := a.Get(32769)
	if p == nil || cap(*p) != 65536 || b.Stats().Used != 65536+24 || a.Get(1) != nil {
		t.Fatal("capacity rounding/admission", b.Stats())
	}
	a.Put(p)
	if b.Stats().Used != 0 {
		t.Fatal("allocator refund")
	}
}
func TestRF05NativeSYNAdmissionBeforeApplicationAccept(t *testing.T) {
	b := nativebudget.New(nil, 280<<10)
	cfg := DefaultConfig()
	cfg.KeepAliveDisabled = true
	cfg.NativeMemoryBudget = b
	local, peer := net.Pipe()
	defer peer.Close()
	s, err := Server(local, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		peer.SetWriteDeadline(time.Now().Add(time.Second))
		for id := uint32(1); id < 1024; id += 2 {
			var hdr [8]byte
			hdr[0] = 1
			hdr[1] = cmdSYN
			binary.LittleEndian.PutUint32(hdr[4:], id)
			if _, e := peer.Write(hdr[:]); e != nil {
				return
			}
		}
	}()
	select {
	case <-s.ProtocolFailureChan():
	case <-time.After(time.Second):
		t.Fatal("unaccepted SYN state bypassed budget")
	}
	s.Close()
	peer.Close()
	<-done
	if b.Stats().Used != 0 || b.Stats().Rejected == 0 {
		t.Fatal("unaccepted state retained", b.Stats())
	}
}
func BenchmarkRF05Allocator(b *testing.B) {
	for _, mode := range []int{0, 1, 2} {
		name := "unbounded"
		a := defaultAllocator
		if mode > 0 {
			name = "bounded"
			a = boundedAllocator(nativebudget.New(nil, 1<<20))
			if mode == 2 {
				name = "production-hierarchy"
				a = boundedAllocator(nativebudget.New(nativebudget.New(nativebudget.New(nativebudget.Process, nativebudget.PoolLimit), nativebudget.ConnectionLimit), nativebudget.ChannelLimit))
			}
		}
		b.Run(name, func(b *testing.B) {
			p := a.Get(1400)
			a.Put(p)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				p := a.Get(1400)
				a.Put(p)
			}
		})
	}
}
