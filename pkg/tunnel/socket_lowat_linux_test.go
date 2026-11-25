package tunnel

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Verify the option on both the dialed socket and the shared listener's
// accepted socket.
func TestTCPTransportUnsentThreshold(t *testing.T) {
	for _, tc := range []struct {
		name string
		dial DialSessionFunc
	}{
		{"http", DialHTTPPlaintext},
		{"ws", DialWS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testTCPTransportUnsentThreshold(t, tc.dial)
		})
	}
}

func testTCPTransportUnsentThreshold(t *testing.T, dial DialSessionFunc) {
	t.Helper()
	server := testTLSServer(t, 0)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	port := server.listener.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	session, err := dial(ctx, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	raw := session.(*SmuxSessionWrapper).transport
	if ws, ok := raw.(*WsConnWrapper); ok {
		raw = ws.UnderlyingConn()
	}
	client := raw.(*net.TCPConn)
	check := func(side string, conn *net.TCPConn) {
		t.Helper()
		raw, err := conn.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var value int
		var optionErr error
		if err = raw.Control(func(fd uintptr) {
			value, optionErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT)
		}); err != nil {
			t.Fatal(err)
		}
		if errors.Is(optionErr, unix.ENOPROTOOPT) || errors.Is(optionErr, unix.EOPNOTSUPP) {
			t.Skip("kernel does not support TCP_NOTSENT_LOWAT")
		}
		if optionErr != nil {
			t.Fatal(optionErr)
		}
		if value != 64*1024 {
			t.Errorf("%s TCP_NOTSENT_LOWAT=%d; want an explicit 65536-byte threshold", side, value)
		}
	}
	check("dialed", client)
	deadline := time.Now().Add(time.Second)
	for {
		var accepted *net.TCPConn
		server.mu.Lock()
		for conn := range server.connections {
			if conn.RemoteAddr().String() == client.LocalAddr().String() {
				accepted, _ = conn.(*net.TCPConn)
			}
		}
		server.mu.Unlock()
		if accepted != nil {
			check("accepted", accepted)
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("server did not accept the test connection")
		}
		time.Sleep(time.Millisecond)
	}
}
