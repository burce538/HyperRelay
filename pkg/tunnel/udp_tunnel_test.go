package tunnel

import (
	"bytes"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestTLSTunnel_UDPPacketStream(t *testing.T) {
	// 1. 启动本地 UDP Echo 目标服务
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

	// 2. 启动 TLS 隧道服务端
	ts := testTLSServer(t, 0)
	// 使用系统自动分配端口
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen TLS server: %v", err)
	}
	ts.listener = l
	tsPort := l.Addr().(*net.TCPAddr).Port
	defer ts.Close()

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go ts.handleIncomingConn(conn)
		}
	}()

	time.Sleep(50 * time.Millisecond)

	// 3. 构造客户端并建立连接
	client, err := testNewClient(t, "tls_simple", fmt.Sprintf("127.0.0.1:%d", tsPort), 1)
	if err != nil {
		t.Fatalf("Failed to create TLS client: %v", err)
	}
	defer client.Close()

	packetStream, err := client.OpenPacketStream("127.0.0.1", echoPort)
	if err != nil {
		t.Fatalf("Failed to open packet stream: %v", err)
	}
	defer packetStream.Close()

	testPackets := [][]byte{
		[]byte("hello UDP over TLS tunnel"),
		bytes.Repeat([]byte("B"), 1200),
		bytes.Repeat([]byte("C"), 40000),
	}

	recvBuf := make([]byte, 65535)
	for i, pkt := range testPackets {
		n, err := packetStream.Write(pkt)
		if err != nil {
			t.Fatalf("[%d] packetStream.Write error: %v", i, err)
		}
		if n != len(pkt) {
			t.Fatalf("[%d] packetStream.Write short write: %d vs %d", i, n, len(pkt))
		}

		rn, err := packetStream.Read(recvBuf)
		if err != nil {
			t.Fatalf("[%d] packetStream.Read error: %v", i, err)
		}
		if rn != len(pkt) {
			t.Fatalf("[%d] packetStream.Read length mismatch: got %d, want %d", i, rn, len(pkt))
		}
		if !bytes.Equal(recvBuf[:rn], pkt) {
			t.Fatalf("[%d] packetStream echo payload mismatch", i)
		}
	}
}

func TestQUICTunnel_UDPPacketStream(t *testing.T) {
	// 1. 启动本地 UDP Echo 目标服务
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

	// 2. 找到一个可用的端口启动 QUIC 隧道
	probeConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("Failed to probe port: %v", err)
	}
	quicPort := probeConn.LocalAddr().(*net.UDPAddr).Port
	probeConn.Close()

	qs := testQUICServer(t, quicPort, nil)
	if err := qs.Start(); err != nil {
		t.Fatalf("Failed to start QUIC tunnel server: %v", err)
	}
	defer qs.Close()

	time.Sleep(50 * time.Millisecond)

	// 3. 构造客户端并建立连接
	client, err := testNewClient(t, "quic", fmt.Sprintf("127.0.0.1:%d", quicPort), 1)
	if err != nil {
		t.Fatalf("Failed to create QUIC client: %v", err)
	}
	defer client.Close()

	packetStream, err := client.OpenPacketStream("127.0.0.1", echoPort)
	if err != nil {
		t.Fatalf("Failed to open packet stream: %v", err)
	}
	defer packetStream.Close()

	testPackets := [][]byte{
		[]byte("hello UDP over QUIC tunnel"),
		bytes.Repeat([]byte("Q"), 1400),
		bytes.Repeat([]byte("U"), 40000),
	}

	recvBuf := make([]byte, 65535)
	for i, pkt := range testPackets {
		n, err := packetStream.Write(pkt)
		if err != nil {
			t.Fatalf("[%d] packetStream.Write error: %v", i, err)
		}
		if n != len(pkt) {
			t.Fatalf("[%d] packetStream.Write short write: %d vs %d", i, n, len(pkt))
		}

		rn, err := packetStream.Read(recvBuf)
		if err != nil {
			t.Fatalf("[%d] packetStream.Read error: %v", i, err)
		}
		if rn != len(pkt) {
			t.Fatalf("[%d] packetStream.Read length mismatch: got %d, want %d", i, rn, len(pkt))
		}
		if !bytes.Equal(recvBuf[:rn], pkt) {
			t.Fatalf("[%d] packetStream echo payload mismatch", i)
		}
	}
}
