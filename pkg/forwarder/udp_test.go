package forwarder

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestUDPForwarder_DirectAndDialer(t *testing.T) {
	// 1. Echo UDP 真实目标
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

	// 2. 启动 UDPForwarder (指定 dialer 转发)
	listenProbe, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("Failed to probe port: %v", err)
	}
	fwdPort := listenProbe.LocalAddr().(*net.UDPAddr).Port
	listenProbe.Close()

	var customDialerCalled atomic.Bool
	customDialer := func(ctx context.Context, network, addr string) (net.Conn, error) {
		customDialerCalled.Store(true)
		return net.Dial(network, addr)
	}

	targetAddr := fmt.Sprintf("127.0.0.1:%d", echoPort)
	fwd, err := NewUDPForwarderWithDialer(999, fwdPort, targetAddr, customDialer)
	if err != nil {
		t.Fatalf("Failed to create UDPForwarder: %v", err)
	}
	defer fwd.Close()

	var trafficReported atomic.Uint64
	onTraffic := func(ruleID uint, delta uint64) {
		trafficReported.Add(delta)
	}

	if err := fwd.Start(onTraffic); err != nil {
		t.Fatalf("Failed to start UDPForwarder: %v", err)
	}

	// 3. 客户端发送数据报至转发器
	clientConn, err := net.Dial("udp", fmt.Sprintf("127.0.0.1:%d", fwdPort))
	if err != nil {
		t.Fatalf("Failed to dial fwdPort: %v", err)
	}
	defer clientConn.Close()

	testData := []byte("testing UDP forwarder with zero alloc pool")
	if _, err := clientConn.Write(testData); err != nil {
		t.Fatalf("Failed to write to forwarder: %v", err)
	}

	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	respBuf := make([]byte, 1024)
	n, err := clientConn.Read(respBuf)
	if err != nil {
		t.Fatalf("Failed to read from forwarder: %v", err)
	}

	if !bytes.Equal(respBuf[:n], testData) {
		t.Fatalf("Data mismatch: got %s, want %s", string(respBuf[:n]), string(testData))
	}

	if !customDialerCalled.Load() {
		t.Fatalf("Custom dialer was never called")
	}

	if trafficReported.Load() == 0 {
		t.Fatalf("Expected traffic to be reported, got 0")
	}
}
