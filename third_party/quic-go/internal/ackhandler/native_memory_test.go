package ackhandler

import (
	"github.com/quic-go/quic-go/internal/monotime"
	"github.com/quic-go/quic-go/internal/protocol"
	"github.com/quic-go/quic-go/internal/wire"
	"github.com/quic-go/quic-go/nativebudget"
	"testing"
)

func TestRF05NativeSentMetadataCapacityAndFailure(t *testing.T) {
	frames := make([]Frame, 1, 1024)
	if nativePacketCost(frames, nil) < 1024*16 {
		t.Fatal("used length instead of backing capacity")
	}
	b := nativebudget.New(nil, 256)
	payloadBudget := nativebudget.New(nil, 512)
	f := wire.NewStreamFrame(1, payloadBudget)
	notified := false
	h := &sentPacketHandler{nativeBudget: b, nativeFailure: func(error) { notified = true }}
	h.SentPacket(monotime.Now(), 0, 0, []StreamFrame{{Frame: f}}, frames, protocol.Encryption1RTT, protocol.ECNNon, 1200, false, false)
	if !notified || b.Stats().Used != 0 || payloadBudget.Stats().Used != 0 {
		t.Fatal("failed history admission kept payload", b.Stats(), payloadBudget.Stats())
	}
}
func TestRF05NativeSentHistoryACKLossAndShutdown(t *testing.T) {
	for _, mode := range []string{"ack", "loss", "path", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			b := nativebudget.New(nil, 4096)
			p := getPacket()
			p.EncryptionLevel = protocol.Encryption1RTT
			if !p.memory.Acquire(b, 512) {
				t.Fatal("fixture")
			}
			p.memory.SetKind(nativebudget.SentHistory)
			h := &sentPacketHandler{hist: *newSentPacketHistory()}
			if mode == "path" {
				h.hist.SentPathProbePacket(0, p)
				h.hist.RemovePathProbe(0)
				h.hist.Remove(0)
			} else {
				h.hist.SentPacket(0, p)
				switch mode {
				case "ack":
					h.hist.Remove(0)
					putPacket(p)
				case "loss":
					h.hist.DeclareLost(0)
				case "shutdown":
					h.ReleaseNative()
				}
			}
			if b.Stats().Used != 0 {
				t.Fatal("history owner retained", b.Stats())
			}
		})
	}
}
