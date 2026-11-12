package tunnel

import (
	"bytes"
	"net"
	"testing"
)

func TestFramedPacketConn(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	p1 := NewFramedPacketConn(c1)
	p2 := NewFramedPacketConn(c2)

	testPackets := [][]byte{
		[]byte("hello"),
		bytes.Repeat([]byte("A"), 1400),
		bytes.Repeat([]byte("X"), 60000),
	}

	go func() {
		for _, pkt := range testPackets {
			n, err := p1.Write(pkt)
			if err != nil {
				t.Errorf("Write error: %v", err)
				return
			}
			if n != len(pkt) {
				t.Errorf("Write short count: got %d, want %d", n, len(pkt))
			}
		}
	}()

	recvBuf := make([]byte, 65535)
	for i, expected := range testPackets {
		n, err := p2.Read(recvBuf)
		if err != nil {
			t.Fatalf("[%d] Read error: %v", i, err)
		}
		if n != len(expected) {
			t.Fatalf("[%d] Read length mismatch: got %d, want %d", i, n, len(expected))
		}
		if !bytes.Equal(recvBuf[:n], expected) {
			t.Fatalf("[%d] Data mismatch", i)
		}
	}
}
