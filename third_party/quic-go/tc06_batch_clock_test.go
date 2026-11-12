//go:build darwin || linux || freebsd

package quic

import (
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go/nativebudget"
	"golang.org/x/net/ipv4"
)

type tc06PacketBatch struct{ calls int }

func (b *tc06PacketBatch) ReadBatch(m []ipv4.Message, _ int) (int, error) {
	b.calls++
	for i := 0; i < 2; i++ {
		m[i].N = 1
		m[i].NN = 0
		m[i].Buffers[0][0] = byte(10*b.calls + i)
		m[i].Addr = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 100 + i}
	}
	return 2, nil
}

func TestTC06ReceiveTimestampBelongsToOneBatch(t *testing.T) {
	b := &tc06PacketBatch{}
	budget := nativebudget.New(nil, 8<<20)
	c := &oobConn{budget: budget, batchConn: b, readPos: batchSize, messages: make([]ipv4.Message, batchSize)}
	for i := range c.messages {
		c.messages[i].Buffers = make([][]byte, 1)
		c.messages[i].OOB = make([]byte, oobBufferSize)
	}
	defer func() {
		for _, buf := range c.buffers {
			if buf != nil {
				buf.Release()
			}
		}
		if budget.Stats().Used != 0 {
			t.Fatal("batch buffers retained", budget.Stats())
		}
	}()
	first, err := c.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	defer first.buffer.Release()
	if first.rcvTime.IsZero() || first.data[0] != 10 {
		t.Fatal("first batch invalid")
	}
	time.Sleep(time.Millisecond)
	second, err := c.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	defer second.buffer.Release()
	if second.rcvTime != first.rcvTime || second.data[0] != 11 || b.calls != 1 {
		t.Fatal("buffered packet reread clock or syscall")
	}
	time.Sleep(time.Millisecond)
	third, err := c.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	defer third.buffer.Release()
	if !third.rcvTime.After(first.rcvTime) || third.data[0] != 20 || b.calls != 2 {
		t.Fatal("next batch reused stale timestamp")
	}
}
