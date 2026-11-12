package tunnel

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"hyperrelay/pkg/diagnostics"
)

// Resource/lifecycle tests inspect the transport beneath optional observation.
func diagnosticUnderlying(conn net.Conn) net.Conn {
	for {
		switch c := conn.(type) {
		case *observedConn:
			conn = c.Conn
		case *poolChannel:
			conn = c.Conn
		default:
			return conn
		}
	}
}

func TestDiagnosticsActualSlotAndPayloadBytes(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	opened := make(chan int, 128)
	p := NewMultiSessionPool("http", "unused:1", 4, func(_ context.Context, _ string, slot int) (Session, error) {
		return &rotationSession{slot: slot, opened: opened}, nil
	})
	defer p.Close()
	for i := 0; i < 8; i++ {
		conn, err := p.OpenPacketStream("127.0.0.1", 1234)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := conn.Write([]byte("payload")); err != nil || n != 7 {
			t.Fatal(n, err)
		}
		conn.Close()
		<-opened
	}
	s := p.diagnostics()
	for _, slot := range s.Slots {
		if slot.Opens != 2 || slot.WriteBytes != 14 || slot.ReadBytes != 0 || slot.Dials != 1 || slot.State != "connected" {
			t.Fatalf("headers or wrong slot counted: %+v", slot)
		}
	}
	// A busy physical dial must not block diagnostics.
	p.sessionMus[0].Lock()
	if state := p.diagnostics().Slots[0].State; state != "busy" {
		t.Fatal(state)
	}
	p.sessionMus[0].Unlock()
}

func TestDiagnosticsQUICReasonsAndDisabled(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	before := QUICDiagnostics()
	recordDatagramSend(nil, 10)
	recordFallbackReason(&quic.DatagramTooLargeError{})
	recordFallbackReason(io.ErrClosedPipe)
	recordFallbackResult(2000, nil)
	recordFallbackResult(0, io.ErrShortWrite)
	after := QUICDiagnostics()
	if after.DatagramSent-before.DatagramSent != 1 || after.DatagramBytes-before.DatagramBytes != 10 || after.FallbackSize-before.FallbackSize != 1 || after.FallbackOther-before.FallbackOther != 1 || after.FallbackSent-before.FallbackSent != 1 || after.FallbackErrors-before.FallbackErrors != 1 {
		t.Fatal(before, after)
	}
	diagnostics.Enabled.Store(false)
	recordDatagramSend(nil, 100)
	if got := QUICDiagnostics(); got != after {
		t.Fatal("disabled counters changed")
	}
	conn := &rotationConn{}
	if got := (&MultiSessionPool{}).observe(conn, 0); got != conn {
		t.Fatal("disabled instrumentation wrapped connection")
	}
}

type observedFailingSession struct{ *rotationSession }

func (s *observedFailingSession) OpenStream() (net.Conn, error) { return nil, io.ErrClosedPipe }

func TestDiagnosticsStreamFallbackCountsActualSlot(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	opened := make(chan int, 16)
	p := NewMultiSessionPool("http", "unused:1", 4, func(_ context.Context, _ string, slot int) (Session, error) {
		s := &rotationSession{slot: slot, opened: opened}
		if slot == 1 {
			return &observedFailingSession{s}, nil
		}
		return s, nil
	})
	defer p.Close()
	c, err := p.OpenStream("127.0.0.1", 1234)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("payload"))
	c.Close()
	s := p.diagnostics()
	if s.Slots[1].OpenErrors != 1 || s.Slots[1].Opens != 0 || s.Slots[2].Opens != 1 || s.Slots[2].WriteBytes != 7 {
		t.Fatal(s)
	}
}

type diagnosticFailingTarget struct{ net.Conn }

func (c *diagnosticFailingTarget) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestDiagnosticsQUICReceiveAndTargetFailureAreSeparate(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	server := testQUICServer(t, 0, func(string, string) (net.Conn, error) {
		c, p := net.Pipe()
		t.Cleanup(func() { p.Close() })
		return &diagnosticFailingTarget{c}, nil
	})
	if e := server.Start(); e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	client, e := testNewClient(t, "quic", server.listener.Addr().String(), 1)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	c, e := client.OpenPacketStream("127.0.0.1", 53531)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	before := QUICDiagnostics()
	wait := func(errors uint64) {
		end := time.Now().Add(time.Second)
		for QUICDiagnostics().TargetWriteErrors < before.TargetWriteErrors+errors {
			if time.Now().After(end) {
				t.Fatal("target failure not observed", QUICDiagnostics())
			}
			time.Sleep(time.Millisecond)
		}
	}
	if _, e = c.Write(make([]byte, 64)); e != nil {
		t.Fatal(e)
	}
	wait(1)
	if _, e = c.Write(make([]byte, 60000)); e != nil {
		t.Fatal(e)
	}
	wait(2)
	after := QUICDiagnostics()
	if after.DatagramReceived-before.DatagramReceived != 1 || after.FallbackReceived-before.FallbackReceived != 1 {
		t.Fatalf("successful receive was hidden by later target failure: before=%+v after=%+v", before, after)
	}
}

// Identical in-memory transport with/without the actual observation wrapper.
// This measures instrumentation cost, not the network's maximum throughput.
type benchmarkConn struct{ net.Conn }

func (benchmarkConn) Read(b []byte) (int, error)  { return len(b), nil }
func (benchmarkConn) Write(b []byte) (int, error) { return len(b), nil }

var benchmarkBytes int

func BenchmarkDiagnosticsPayload(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		name := "off"
		if enabled {
			name = "on"
		}
		b.Run(name, func(b *testing.B) {
			old := diagnostics.Enabled.Swap(enabled)
			defer diagnostics.Enabled.Store(old)
			p := &MultiSessionPool{observed: make([]slotCounters, 1)}
			conn := p.observe(benchmarkConn{}, 0)
			payload := make([]byte, 1400)
			b.SetBytes(2800)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				n, _ := conn.Write(payload)
				m, _ := conn.Read(payload)
				benchmarkBytes = n + m
			}
		})
	}
}
