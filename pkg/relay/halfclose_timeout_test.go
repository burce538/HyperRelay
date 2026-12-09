package relay

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestP1_HalfCloseDrainTimeoutClosesStalledPeer(t *testing.T) {
	prev := HalfCloseDrainTimeout
	HalfCloseDrainTimeout = 150 * time.Millisecond
	t.Cleanup(func() { HalfCloseDrainTimeout = prev })

	lnL, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lnL.Close()
	lnR, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lnR.Close()

	clientDone := make(chan *net.TCPConn, 1)
	go func() {
		c, _ := net.Dial("tcp", lnL.Addr().String())
		clientDone <- c.(*net.TCPConn)
	}()
	leftSrv, err := lnL.Accept()
	if err != nil {
		t.Fatal(err)
	}
	client := <-clientDone
	defer client.Close()

	backendDone := make(chan *net.TCPConn, 1)
	go func() {
		c, _ := lnR.Accept()
		backendDone <- c.(*net.TCPConn)
	}()
	rightCli, err := net.Dial("tcp", lnR.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	backend := <-backendDone
	defer backend.Close()

	relayDone := make(chan struct{})
	go func() {
		Streams(leftSrv, rightCli)
		close(relayDone)
	}()

	// Client sends data + clean FIN, backend reads EOF and deliberately hangs without closing.
	if _, err := client.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if err := client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	buf, err := io.ReadAll(backend)
	if err != nil || string(buf) != "ping" {
		t.Fatalf("unexpected backend read: %q err=%v", string(buf), err)
	}

	select {
	case <-relayDone:
	case <-time.After(2 * time.Second):
		t.Fatal("relay.Streams hung indefinitely after peer half-close")
	}
}
