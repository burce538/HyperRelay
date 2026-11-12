package forwarder

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func pipeUDPSession(t *testing.T) (*UDPForwarder, *net.UDPConn, chan net.Conn) {
	t.Helper()
	peers := make(chan net.Conn, 16)
	fwd, _ := NewUDPForwarderWithDialer(1, 0, "pipe:1", func(context.Context, string, string) (net.Conn, error) {
		conn, peer := net.Pipe()
		peers <- peer
		go func() { defer peer.Close(); _, _ = io.Copy(peer, peer) }()
		return conn, nil
	})
	if err := fwd.Start(nil); err != nil {
		t.Fatal(err)
	}
	client, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: fwd.listener.LocalAddr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); fwd.Close() })
	return fwd, client, peers
}

func udpRoundTrip(t *testing.T, client *net.UDPConn) {
	t.Helper()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	if _, err := client.Write([]byte("echo")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := client.Read(buf)
	if err != nil || string(buf[:n]) != "echo" {
		t.Fatalf("echo=%q err=%v", buf[:n], err)
	}
}

func TestUDPFailedSessionIsRetiredAndRedialed(t *testing.T) {
	fwd, client, peers := pipeUDPSession(t)
	udpRoundTrip(t, client)
	peer := <-peers
	_ = peer.Close()
	deadline := time.Now().Add(time.Second)
	for {
		count := fwd.Stats().Sessions
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed UDP session remains in map")
		}
		time.Sleep(time.Millisecond)
	}
	udpRoundTrip(t, client)
	select {
	case <-peers:
	case <-time.After(time.Second):
		t.Fatal("session was not redialed")
	}
}

func TestUDPReturnTrafficRefreshesActivity(t *testing.T) {
	fwd, client, peers := pipeUDPSession(t)
	udpRoundTrip(t, client)
	peer := <-peers
	session := leaseFirst(fwd)
	old := packetStamp(time.Now().Add(-time.Minute))
	session.lastActive.Store(old)
	go func() { _, _ = peer.Write([]byte("return-only")) }()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 64)
	n, err := client.Read(buf)
	if err != nil || string(buf[:n]) != "return-only" {
		t.Fatalf("return data=%q err=%v", buf[:n], err)
	}
	if session.lastActive.Load() <= old {
		t.Fatal("return-only traffic did not refresh activity")
	}
}

func TestUDPSessionRetirementPreservesReplacement(t *testing.T) {
	fwd, _ := NewUDPForwarder(1, 0, "unused:1")
	defer fwd.Close()
	key := clientKey{port: 1234}
	makeSession := func() *UDPSession {
		conn, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return &UDPSession{targetConn: conn, sendQueue: make(chan queuedPacket, 8)}
	}
	old, replacement := makeSession(), makeSession()
	replacement.lastActive.Store(packetNow())
	testStoreUDPSession(fwd.PacketEngine, key, replacement)
	fwd.retireSession(key, old)
	if fwd.sessionTable.lookup(key) != replacement {
		t.Fatal("old generation removed replacement")
	}
	fwd.expireSessions(time.Now(), time.Minute)
	if fwd.sessionTable.lookup(key) != replacement {
		t.Fatal("active session expired")
	}
	replacement.lastActive.Store(packetStamp(time.Now().Add(-2 * time.Minute)))
	fwd.expireSessions(time.Now(), time.Minute)
	if fwd.Stats().Sessions != 0 {
		t.Fatal("idle session was not removed")
	}
}
