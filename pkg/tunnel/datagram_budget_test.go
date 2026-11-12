package tunnel

import (
	"net"
	"testing"
)

func TestQUICReceiveBudgetReturnsAllQueuedPayloadOnClose(t *testing.T) {
	target, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer target.Close()
	server := testQUICServer(t, 0, nil)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := testNewClient(t, "quic", server.listener.Addr().String(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	before := datagramReceiveBudget.Used()
	conn, err := client.OpenPacketStream("127.0.0.1", target.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	dg := diagnosticUnderlying(conn).(*QuicDatagramConn)
	for i := 0; i < 200; i++ {
		dg.deliverPacket(make([]byte, 65507))
	}
	if dg.receiveDrops.Load() == 0 || dg.receiveBudget.Used() > dg.receiveBudget.Limit() {
		t.Fatal("receive overload exceeded declared budget")
	}
	conn.Close()
	if dg.receiveBudget.Used() != 0 || datagramReceiveBudget.Used() != before {
		t.Fatal("closing datagram connection retained queued payload budget")
	}
}
