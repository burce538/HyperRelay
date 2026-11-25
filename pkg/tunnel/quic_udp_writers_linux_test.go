package tunnel

import (
	"fmt"
	"net"
	"testing"
	"time"
)

func TestQUICListenerWritersKeepEndpointAndReleasePort(t *testing.T) {
	listen := func(addr *net.UDPAddr) *net.UDPConn {
		t.Helper()
		conn, err := net.ListenUDP("udp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	base := listen(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	peer := listen(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	local := base.LocalAddr().(*net.UDPAddr)
	remote := peer.LocalAddr().(*net.UDPAddr)
	wrapped, ok := wrapQUICListenerSocket(base).(*quicUDPListenerSocket)
	if !ok {
		t.Fatal("could not duplicate UDP writers")
	}
	t.Cleanup(func() { _ = wrapped.Close() })

	descriptors := make(map[uintptr]struct{}, quicUDPWriterCount)
	for _, writer := range wrapped.writers {
		fd, err := writer.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		if err := fd.Control(func(raw uintptr) { descriptors[raw] = struct{}{} }); err != nil {
			t.Fatal(err)
		}
	}
	if len(descriptors) != quicUDPWriterCount {
		t.Fatalf("got %d distinct writer descriptors", len(descriptors))
	}
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for seq := range 2 * quicUDPWriterCount {
		payload := fmt.Appendf(nil, "udp %d", seq)
		if n, _, err := wrapped.WriteMsgUDP(payload, nil, remote); err != nil || n != len(payload) {
			t.Fatalf("WriteMsgUDP = %d, %v", n, err)
		}
		var buf [32]byte
		n, from, err := peer.ReadFromUDP(buf[:])
		if err != nil || string(buf[:n]) != string(payload) || from.String() != local.String() {
			t.Fatalf("received %q from %v: %v", buf[:n], from, err)
		}
	}
	if err := wrapped.Close(); err != nil {
		t.Fatal(err)
	}
	listen(local)
}
