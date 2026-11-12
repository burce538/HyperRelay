package tunnel

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

func TestQUICDatagramConcurrentCloseAndDelivery(t *testing.T) {
	target, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	server := testQUICServer(t, 0, nil)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := testNewClient(t, "quic", fmt.Sprintf("127.0.0.1:%d", server.listener.Addr().(*net.UDPAddr).Port), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for round := 0; round < 50; round++ {
		conn, err := client.OpenPacketStream("127.0.0.1", target.LocalAddr().(*net.UDPAddr).Port)
		if err != nil {
			t.Fatal(err)
		}
		dg, ok := diagnosticUnderlying(conn).(*QuicDatagramConn)
		if !ok {
			t.Fatal("expected native datagram connection")
		}
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 1000; j++ {
					dg.deliverPacket([]byte("delivery"))
				}
			}()
		}
		time.Sleep(100 * time.Microsecond)
		_ = conn.Close()
		wg.Wait()
	}
}
