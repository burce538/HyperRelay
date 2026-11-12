package forwarder

import (
	"net"
	"runtime"
	"testing"
	"time"

	"hyperrelay/pkg/diagnostics"
)

func TestDiagnosticsUDPStagesAndRetirement(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	target := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	client := udpPolicyClient(t, f, "127.0.0.1")
	for i := 0; i < 128; i++ {
		udpRoundTrip(t, client)
	}
	// The socket read may return immediately before the sender records success.
	deadline := time.Now().Add(time.Second)
	for {
		s := f.Stats()
		if s.ForwardedPackets == 128 && s.ReturnPackets == 128 && s.QueuedBufferBytes == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stages did not settle: %+v", s)
		}
		time.Sleep(time.Millisecond)
	}
	s := f.Stats()
	if s.ReceivedPackets != 128 || s.ReceivedBytes != 512 || s.ForwardedBytes != 512 || s.ReturnBytes != 512 || s.SessionsCreated != 1 || s.QueueWaitSamples == 0 || s.QueueWaitMaxNS <= 0 || s.QueueWaitNS == 0 {
		t.Fatalf("incorrect stage counts: %+v", s)
	}
	if runtime.GOOS == "linux" && (!s.Socket.Available || s.Socket.ReadBytes <= 0 || s.Socket.WriteBytes <= 0) {
		t.Fatalf("Linux socket values missing: %+v", s.Socket)
	}
	f.expireSessions(time.Now().Add(2*time.Minute), time.Minute)
	f.Close()
	s = f.Stats()
	if s.Sessions != 0 || s.QueuedPackets != 0 || s.QueuedBufferBytes != 0 || s.SessionsClosed != 1 || s.ClosedIdle != 1 || s.ClosedShutdown != 0 {
		t.Fatalf("retirement counts wrong: %+v", s)
	}
}

func BenchmarkDiagnosticsUDPQueue(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		name := "off"
		if enabled {
			name = "on"
		}
		b.Run(name, func(b *testing.B) {
			old := diagnostics.Enabled.Swap(enabled)
			defer diagnostics.Enabled.Store(old)
			f, _ := NewUDPForwarder(1, 0, "unused:1")
			defer f.Close()
			addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
			s := &UDPSession{sendQueue: make(chan queuedPacket, 128)}
			testStoreUDPSession(f.PacketEngine, getClientKey(addr), s)
			payload := make([]byte, 1400)
			b.SetBytes(1400)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.PacketEngine.HandlePacket(payload, addr, nil)
				(<-s.sendQueue).packet.Release()
			}
		})
	}
}
