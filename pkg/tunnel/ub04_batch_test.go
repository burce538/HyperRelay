package tunnel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
	"testing"
)

type ub04Sink struct {
	net.Conn
	limit  int
	calls  int
	closed bool
	data   []byte
}

func (c *ub04Sink) Write(b []byte) (int, error) {
	c.calls++
	n := len(b)
	if c.limit >= 0 && n > c.limit {
		n = c.limit
	}
	c.data = append(c.data, b[:n]...)
	return n, nil
}
func (c *ub04Sink) Close() error { c.closed = true; return nil }
func TestUB04FramedPrefixEveryBoundary(t *testing.T) {
	packets := [][]byte{[]byte("abc"), nil, []byte("12345")}
	wire := []byte{0, 3, 'a', 'b', 'c', 0, 0, 0, 5, '1', '2', '3', '4', '5'}
	for cut := 0; cut <= len(wire); cut++ {
		raw := &ub04Sink{limit: cut}
		framed := NewFramedPacketConn(raw)
		n, e := framed.WritePacketBatch(packets, make([]byte, pool.BufferSize))
		expected := 0
		for _, end := range []int{5, 7, 14} {
			if cut >= end {
				expected++
			}
		}
		if n != expected || raw.calls != 1 || !bytes.Equal(raw.data, wire[:cut]) {
			t.Fatal(cut, n, expected, raw.calls, raw.data)
		}
		if cut < len(wire) {
			if !errors.Is(e, io.ErrShortWrite) || !raw.closed {
				t.Fatal("partial frame not retired", cut, e)
			}
		} else if e != nil || raw.closed {
			t.Fatal(cut, e)
		}
	}
}

func TestUB04EmptyPacketNeedsCompleteSingleFrameHeader(t *testing.T) {
	for _, cut := range []int{0, 1, 2} {
		raw := &ub04Sink{limit: cut}
		n, e := NewFramedPacketConn(raw).Write(nil)
		if n != 0 {
			t.Fatal(n)
		}
		if cut < 2 {
			if !errors.Is(e, io.ErrShortWrite) || !raw.closed {
				t.Fatal("accepted partial empty frame", cut, e)
			}
		} else if e != nil {
			t.Fatal(e)
		}
	}
}
func TestUB04BatchWrappersPreserveCheckAndObservation(t *testing.T) {
	raw := &ub04Sink{limit: -1}
	stats := &slotCounters{}
	observed := &observedConn{Conn: NewFramedPacketConn(raw), stats: stats}
	channel, e := adaptLegacyPacket(observed)
	if e != nil {
		t.Fatal(e)
	}
	view, release, e := relay.BorrowIO(PacketConn(channel))
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	revoked := false
	guarded := &relay.WorkerIO{Conn: view, Check: func() error {
		if revoked {
			return ErrTunnelAuthorization
		}
		return nil
	}}
	w, m := relay.BatchWriter(guarded)
	if m != relay.PacketStream {
		t.Fatal(m)
	}
	if n, e := w.WritePacketBatch([][]byte{[]byte("ab"), []byte("c")}, make([]byte, pool.BufferSize)); n != 2 || e != nil || stats.writeBytes.Load() != 3 {
		t.Fatal(n, e, stats.writeBytes.Load())
	}
	revoked = true
	if n, e := w.WritePacketBatch([][]byte{[]byte("no")}, make([]byte, pool.BufferSize)); n != 0 || !errors.Is(e, ErrTunnelAuthorization) || raw.calls != 1 {
		t.Fatal("guard bypass", n, e)
	}
}

type ub04Source struct {
	net.Conn
	*bytes.Reader
}

func (c ub04Source) Read(b []byte) (int, error) { return c.Reader.Read(b) }

type ub04NativeSink struct {
	ub04Sink
	packets [][]byte
	batches int
}

func (c *ub04NativeSink) PacketBatchMode() relay.PacketBatchMode { return relay.PacketNative }
func (c *ub04NativeSink) Write(b []byte) (int, error) {
	c.packets = append(c.packets, append([]byte{}, b...))
	return len(b), nil
}
func (c *ub04NativeSink) WritePacketBatch(p [][]byte, _ []byte) (int, error) {
	c.batches++
	for _, b := range p {
		c.Write(b)
	}
	return len(p), nil
}
func TestUB04ReadyFramesPreserveLargeAndEmptyPackets(t *testing.T) {
	packets := [][]byte{nil, []byte("small"), bytes.Repeat([]byte{23}, 65507), []byte("tail")}
	var wire bytes.Buffer
	for _, p := range packets {
		binary.Write(&wire, binary.BigEndian, uint16(len(p)))
		wire.Write(p)
	}
	target := &ub04NativeSink{}
	e := copyFramesToPackets(ub04Source{Reader: bytes.NewReader(wire.Bytes())}, target)
	if e != io.EOF || len(target.packets) != len(packets) || target.batches == 0 {
		t.Fatal(e, len(target.packets), target.batches)
	}
	for i, p := range packets {
		if !bytes.Equal(p, target.packets[i]) {
			t.Fatal("content", i)
		}
	}
	// Complete prefix still delivered before a truncated final frame.
	target = &ub04NativeSink{}
	e = copyFramesToPackets(ub04Source{Reader: bytes.NewReader(wire.Bytes()[:wire.Len()-1])}, target)
	if e != io.ErrUnexpectedEOF || len(target.packets) != 3 {
		t.Fatal(e, len(target.packets))
	}
}
