package tunnel

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtaci/smux"
)

func TestTLSPhysicalRetirementDoesNotWaitForCloseNotify(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	serverConfig, err := GenerateTLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	server := tls.Server(right, serverConfig)
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Handshake() }()
	client := tls.Client(left, &tls.Config{InsecureSkipVerify: true})
	if err := client.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
	cfg := smux.DefaultConfig()
	cfg.KeepAliveDisabled = true
	session, err := smux.Client(client, cfg)
	if err != nil {
		t.Fatal(err)
	}
	wrapper := &SmuxSessionWrapper{Session: session, transport: left}
	start := time.Now()
	wrapper.Close()
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("physical retirement waited for TLS close_notify")
	}
}

func TestPhysicalReadFailureIsUnusableBeforeKeepalive(t *testing.T) {
	left, right := net.Pipe()
	client, err := smux.Client(left, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	wrapper := &SmuxSessionWrapper{Session: client}
	right.Close()
	deadline := time.Now().Add(time.Second)
	for !wrapper.IsClosed() {
		if time.Now().After(deadline) {
			t.Fatal("failed transport remained available until keepalive")
		}
		time.Sleep(time.Millisecond)
	}
}

type gatedWriteConn struct {
	net.Conn
	blocked atomic.Bool
	stop    chan struct{}
	once    sync.Once
}

func (c *gatedWriteConn) Write(b []byte) (int, error) {
	if c.blocked.Load() {
		<-c.stop
		return 0, net.ErrClosed
	}
	return c.Conn.Write(b)
}
func (c *gatedWriteConn) Close() error {
	c.once.Do(func() { close(c.stop); c.Conn.Close() })
	return nil
}

func TestManagedCloseInterruptsPendingFIN(t *testing.T) {
	left, right := net.Pipe()
	gate := &gatedWriteConn{Conn: left, stop: make(chan struct{})}
	client, err := smux.Client(gate, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := smux.Server(right, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	session := &SmuxSessionWrapper{Session: client}
	conn, err := session.OpenStreamContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	peer, err := server.AcceptStream()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	gate.blocked.Store(true)
	done := make(chan error, 1)
	go func() { done <- conn.(interface{ CloseWrite() error }).CloseWrite() }()
	time.Sleep(10 * time.Millisecond)
	start := time.Now()
	conn.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("FIN waiter survived rule close")
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("rule close waited for ordered FIN on blocked transport")
	}
	client.Close()
}

func TestManagedCloseInterruptsPendingWrite(t *testing.T) {
	left, right := net.Pipe()
	gate := &gatedWriteConn{Conn: left, stop: make(chan struct{})}
	client, err := smux.Client(gate, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := smux.Server(right, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	session := &SmuxSessionWrapper{Session: client}
	conn, err := session.OpenStreamContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	peer, err := server.AcceptStream()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	gate.blocked.Store(true)
	done := make(chan error, 1)
	go func() { _, err := conn.Write([]byte("payload")); done <- err }()
	time.Sleep(10 * time.Millisecond)
	conn.Close()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		client.Close()
		t.Fatal("data writer survived stream close on a blocked shared transport")
	}
	client.Close()
}
