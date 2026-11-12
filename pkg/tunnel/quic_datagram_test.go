package tunnel

import (
	"bytes"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestQUICDatagram_HighSpeedAndFallback(t *testing.T) {
	// 1. Echo UDP 服务
	echoConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("Failed to listen UDP echo: %v", err)
	}
	defer echoConn.Close()
	echoPort := echoConn.LocalAddr().(*net.UDPAddr).Port

	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := echoConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = echoConn.WriteToUDP(buf[:n], addr)
		}
	}()

	// 2. QUIC Tunnel Server
	probeConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("Failed to probe port: %v", err)
	}
	quicPort := probeConn.LocalAddr().(*net.UDPAddr).Port
	probeConn.Close()

	qs := testQUICServer(t, quicPort, nil)
	if err := qs.Start(); err != nil {
		t.Fatalf("Failed to start QUIC server: %v", err)
	}
	defer qs.Close()

	time.Sleep(50 * time.Millisecond)

	// 3. Client
	client, err := testNewClient(t, "quic", fmt.Sprintf("127.0.0.1:%d", quicPort), 1)
	if err != nil {
		t.Fatalf("Failed to create QUIC client: %v", err)
	}
	defer client.Close()

	conn, err := client.OpenPacketStream("127.0.0.1", echoPort)
	if err != nil {
		t.Fatalf("Failed to open packet stream: %v", err)
	}
	defer conn.Close()

	// 4. 发送 500 个标准 1200 字节数据报 (验证 Datagram 高速通道)
	pkt1200 := bytes.Repeat([]byte("D"), 1200)
	recvBuf := make([]byte, 65535)

	start := time.Now()
	for i := 0; i < 500; i++ {
		binarySeq := fmt.Sprintf("SEQ-%05d-", i)
		copy(pkt1200, []byte(binarySeq))

		if _, err := conn.Write(pkt1200); err != nil {
			t.Fatalf("Write seq %d failed: %v", i, err)
		}

		rn, err := conn.Read(recvBuf)
		if err != nil {
			t.Fatalf("Read seq %d failed: %v", i, err)
		}
		if rn != len(pkt1200) {
			t.Fatalf("Length mismatch at seq %d: got %d, want %d", i, rn, len(pkt1200))
		}
		if !bytes.Equal(recvBuf[:rn], pkt1200) {
			t.Fatalf("Payload mismatch at seq %d", i)
		}
	}
	t.Logf("500 Datagram Round-Trips completed in %v (avg %.2f µs/pkt)", time.Since(start), float64(time.Since(start).Microseconds())/500)

	// 5. 测试超限包 (45000 字节，远超 PMTU，验证透明 Fallback Stream)
	pktOversized := bytes.Repeat([]byte("X"), 45000)
	if _, err := conn.Write(pktOversized); err != nil {
		t.Fatalf("Write oversized packet failed: %v", err)
	}
	rn, err := conn.Read(recvBuf)
	if err != nil {
		t.Fatalf("Read oversized packet failed: %v", err)
	}
	if rn != len(pktOversized) || !bytes.Equal(recvBuf[:rn], pktOversized) {
		t.Fatalf("Oversized packet echo mismatch: got %d bytes", rn)
	}
	t.Logf("Oversized 45000-byte Fallback packet successfully echoed!")
}
