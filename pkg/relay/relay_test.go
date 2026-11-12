package relay

import (
	"net"
	"testing"
	"time"
)

func TestStreamsAbortUnblocksBothPumps(t *testing.T) {
	pair := func() (*net.TCPConn, *net.TCPConn) {
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		client, err := net.DialTCP("tcp4", nil, listener.Addr().(*net.TCPAddr))
		if err != nil {
			t.Fatal(err)
		}
		server, err := listener.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close(); server.Close() })
		return client, server
	}
	left, ingress := pair()
	right, egress := pair()
	done := make(chan struct{})
	go func() { Streams(ingress, egress); close(done) }()
	_, _ = left.Write([]byte("pending"))
	_ = right.SetLinger(0)
	_ = right.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay goroutines survived peer reset")
	}
}

func TestStreamsUnsupportedHalfCloseStillTerminates(t *testing.T) {
	left, client := net.Pipe()
	right, target := net.Pipe()
	defer client.Close()
	defer target.Close()
	done := make(chan struct{})
	go func() { Streams(left, right); close(done) }()
	client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unsupported half-close left a blocked pump")
	}
}
