package tunnel

import (
	"net"
	"testing"

	"hyperrelay/pkg/pool"
)

func ownershipDatagram(t *testing.T) *QuicDatagramConn {
	t.Helper()
	target, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { target.Close() })
	server := testQUICServer(t, 0, nil)
	if e := server.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { server.Close() })
	client, e := testNewClient(t, "quic", server.listener.Addr().String(), 1)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { client.Close() })
	conn, e := client.OpenPacketStream("127.0.0.1", target.LocalAddr().(*net.UDPAddr).Port)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { conn.Close() })
	return diagnosticUnderlying(conn).(*QuicDatagramConn)
}

func TestRF03QUICShortAndEmptyReadsReturnFullReservation(t *testing.T) {
	c := ownershipDatagram(t)
	before := datagramReceiveBudget.Used()
	c.deliverPacket([]byte("abcdef"))
	if c.receiveBudget.Used() != 6+pool.PacketMetadataBytes {
		t.Fatal("receive metadata not reserved")
	}
	b := make([]byte, 2)
	n, e := c.Read(b)
	if e != nil || n != 2 || string(b) != "ab" {
		t.Fatal(n, e, string(b))
	}
	if c.receiveBudget.Used() != 0 || datagramReceiveBudget.Used() != before {
		t.Fatal("short application buffer changed the release charge")
	}
	c.deliverPacket(nil)
	n, e = c.Read(b)
	if e != nil || n != 0 || c.receiveBudget.Used() != 0 || datagramReceiveBudget.Used() != before {
		t.Fatal("empty datagram lost its boundary or reservation", n, e)
	}
}

func TestRF03QUICDequeuedPacketKeepsBudgetAcrossClose(t *testing.T) {
	c := ownershipDatagram(t)
	before := datagramReceiveBudget.Used()
	c.deliverPacket([]byte("held"))
	p := <-c.recvQueue
	c.receiveSlots.Release()
	c.Close()
	if string(p.Bytes()) != "held" || c.receiveBudget.Used() != 4+pool.PacketMetadataBytes || datagramReceiveBudget.Used() != before+4+pool.PacketMetadataBytes {
		t.Fatal("Close returned a consumer-owned packet early")
	}
	p.Release()
	p.Release()
	if c.receiveBudget.Used() != 0 || datagramReceiveBudget.Used() != before {
		t.Fatal("dequeued packet did not return original budgets")
	}
}

func TestUB01QUICQueueRejectsBeforeCopy(t *testing.T) {
	c := ownershipDatagram(t)
	c.recvQueue = make(chan pool.Packet, 1)
	c.receiveBudget = pool.NewByteBudget(4 + pool.PacketMetadataBytes)
	c.deliverPacket([]byte("held"))
	for i := 0; i < 100; i++ {
		c.deliverPacket([]byte("more"))
	}
	if c.receiveBudget.Denied() != 0 || c.receiveDrops.Load() != 100 || c.receiveSlots.Used() != 1 {
		t.Fatal("full queue borrowed storage", c.receiveBudget.Denied(), c.receiveDrops.Load())
	}
	c.Close()
	if c.receiveSlots.Used() != 0 || c.receiveBudget.Used() != 0 {
		t.Fatal("queue or storage retained")
	}
}
