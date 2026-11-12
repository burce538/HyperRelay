package tunnel

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestAllFourProtocols_TCP_and_UDP(t *testing.T) {
	// 1. 启动 TCP Echo 服务器
	tcpL, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen TCP echo failed: %v", err)
	}
	defer tcpL.Close()
	tcpPort := tcpL.Addr().(*net.TCPAddr).Port

	go func() {
		for {
			c, err := tcpL.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// 2. 启动 UDP Echo 服务器
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("Listen UDP echo failed: %v", err)
	}
	defer udpConn.Close()
	udpPort := udpConn.LocalAddr().(*net.UDPAddr).Port

	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := udpConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = udpConn.WriteToUDP(buf[:n], addr)
		}
	}()

	// 3. 启动统一 TCP 隧道服务器 (同时支持 tls_simple, http, ws)
	tlsServer := testTLSServer(t, 0)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen tls server failed: %v", err)
	}
	tlsServer.listener = l
	tunnelTCPPort := l.Addr().(*net.TCPAddr).Port
	defer tlsServer.Close()

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go tlsServer.handleIncomingConn(conn)
		}
	}()

	// 4. 启动 QUIC 隧道服务器
	probeConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("Probe quic port failed: %v", err)
	}
	quicPort := probeConn.LocalAddr().(*net.UDPAddr).Port
	probeConn.Close()

	quicServer := testQUICServer(t, quicPort, nil)
	if err := quicServer.Start(); err != nil {
		t.Fatalf("Start quic server failed: %v", err)
	}
	defer quicServer.Close()

	time.Sleep(50 * time.Millisecond)

	// 测试 4 种协议
	protocols := []struct {
		name string
		addr string
	}{
		{name: "quic", addr: fmt.Sprintf("127.0.0.1:%d", quicPort)},
		{name: "tls_simple", addr: fmt.Sprintf("127.0.0.1:%d", tunnelTCPPort)},
		{name: "http", addr: fmt.Sprintf("127.0.0.1:%d", tunnelTCPPort)},
		{name: "ws", addr: fmt.Sprintf("127.0.0.1:%d", tunnelTCPPort)},
	}

	for _, proto := range protocols {
		t.Run(proto.name, func(t *testing.T) {
			client, err := testNewClient(t, proto.name, proto.addr, 2)
			if err != nil {
				t.Fatalf("[%s] NewClient failed: %v", proto.name, err)
			}
			defer client.Close()

			// 1. TCP Stream Echo 测试
			tcpStream, err := client.OpenStream("127.0.0.1", tcpPort)
			if err != nil {
				t.Fatalf("[%s] OpenStream failed: %v", proto.name, err)
			}
			defer tcpStream.Close()

			msg := []byte("Hello TCP over " + proto.name)
			if _, err := tcpStream.Write(msg); err != nil {
				t.Fatalf("[%s] tcpStream.Write failed: %v", proto.name, err)
			}
			reply := make([]byte, len(msg))
			if _, err := io.ReadFull(tcpStream, reply); err != nil {
				t.Fatalf("[%s] tcpStream.Read failed: %v", proto.name, err)
			}
			if !bytes.Equal(msg, reply) {
				t.Fatalf("[%s] tcpStream echo mismatch: got %s, want %s", proto.name, string(reply), string(msg))
			}

			// 2. UDP PacketStream Echo 测试
			pktStream, err := client.OpenPacketStream("127.0.0.1", udpPort)
			if err != nil {
				t.Fatalf("[%s] OpenPacketStream failed: %v", proto.name, err)
			}
			defer pktStream.Close()

			udpMsg := []byte("Hello UDP over " + proto.name)
			if _, err := pktStream.Write(udpMsg); err != nil {
				t.Fatalf("[%s] pktStream.Write failed: %v", proto.name, err)
			}
			udpReply := make([]byte, 1024)
			n, err := pktStream.Read(udpReply)
			if err != nil {
				t.Fatalf("[%s] pktStream.Read failed: %v", proto.name, err)
			}
			if !bytes.Equal(udpMsg, udpReply[:n]) {
				t.Fatalf("[%s] pktStream echo mismatch: got %s, want %s", proto.name, string(udpReply[:n]), string(udpMsg))
			}
		})
	}
}
