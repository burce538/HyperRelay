package forwarder

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestTCPForwarderCloseStopsActiveConnections(t *testing.T) {
	target, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		conn, err := target.Accept()
		if err == nil {
			defer conn.Close()
			_, _ = io.Copy(conn, conn)
		}
	}()
	fwd := NewTCPForwarder(1, 0, target.Addr().String())
	if err := fwd.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer fwd.Close()
	client, err := net.Dial("tcp4", fwd.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	_, _ = client.Write([]byte("before"))
	buf := make([]byte, 6)
	if _, err := io.ReadFull(client, buf); err != nil {
		t.Fatal(err)
	}
	fwd.Close()
	_, _ = client.Write([]byte("after"))
	_ = client.SetReadDeadline(time.Now().Add(time.Second))
	if n, err := client.Read(buf); n > 0 || err == nil {
		t.Fatalf("connection survived forwarder close: n=%d err=%v", n, err)
	}
}
