package tunnel

import (
	"bytes"
	"fmt"
	"net"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A local packet relay drops both directions after a real authenticated channel
// is established. It changes neither MTU nor the host routing/firewall state.
type quicBlackholeRelay struct {
	front, back *net.UDPConn
	server      *net.UDPAddr
	drop        atomic.Bool
	mu          sync.Mutex
	peer        *net.UDPAddr
	wg          sync.WaitGroup
}

func newQUICBlackholeRelay(t *testing.T, server string) *quicBlackholeRelay {
	t.Helper()
	remote, err := net.ResolveUDPAddr("udp4", server)
	if err != nil {
		t.Fatal(err)
	}
	if remote.IP.IsUnspecified() {
		remote.IP = net.IPv4(127, 0, 0, 1)
	}
	front, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	back, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		front.Close()
		t.Fatal(err)
	}
	r := &quicBlackholeRelay{front: front, back: back, server: remote}
	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		b := make([]byte, 65535)
		for {
			n, a, e := front.ReadFromUDP(b)
			if e != nil {
				return
			}
			r.mu.Lock()
			r.peer = a
			r.mu.Unlock()
			if !r.drop.Load() {
				_, _ = back.WriteToUDP(b[:n], remote)
			}
		}
	}()
	go func() {
		defer r.wg.Done()
		b := make([]byte, 65535)
		for {
			n, _, e := back.ReadFromUDP(b)
			if e != nil {
				return
			}
			r.mu.Lock()
			a := r.peer
			r.mu.Unlock()
			if a != nil && !r.drop.Load() {
				_, _ = front.WriteToUDP(b[:n], a)
			}
		}
	}()
	t.Cleanup(func() { front.Close(); back.Close(); r.wg.Wait() })
	return r
}

func saturatedDatagramFixture(t *testing.T) (*quicBlackholeRelay, net.Conn, net.Conn, *QuicDatagramConn, <-chan error) {
	t.Helper()
	echo, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
	go func() {
		b := make([]byte, 65535)
		for {
			n, a, e := echo.ReadFromUDP(b)
			if e != nil {
				return
			}
			_, _ = echo.WriteToUDP(b[:n], a)
		}
	}()
	server := testQUICServer(t, 0, nil)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	relay := newQUICBlackholeRelay(t, server.listener.Addr().String())
	identity := NewIdentity()
	rawClient, err := NewClient("quic", relay.front.LocalAddr().String(), 1, &ClientSecurity{Identity: identity, Peer: server.security.Identity.PublicKey(), AllowPlaintext: true, DefaultScope: 1})
	if err != nil {
		t.Fatal(err)
	}
	client := &fixtureClient{Client: rawClient, server: server.security, peer: identity.PublicKey(), targets: make(map[string]bool)}
	t.Cleanup(func() { client.Close() })
	port := echo.LocalAddr().(*net.UDPAddr).Port
	a, err := client.OpenPacketStream("127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	b, err := client.OpenPacketStream("127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	dg, ok := diagnosticUnderlying(a).(*QuicDatagramConn)
	if !ok {
		t.Fatal("Expected Datagram channel")
	}
	peer := diagnosticUnderlying(b).(*QuicDatagramConn)
	if dg.conn != peer.conn {
		t.Fatal("Channels must share the same physical connection")
	}
	relay.drop.Store(true)
	done := make(chan error, 1)
	errors := make(chan error, 32)
	var writers sync.WaitGroup
	for w := 0; w < 32; w++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			payload := bytes.Repeat([]byte{0x51}, 512)
			for i := 0; i < 10000; i++ {
				if _, e := a.Write(payload); e != nil {
					errors <- e
					return
				}
			}
			errors <- fmt.Errorf("Send queue was not saturated")
		}()
	}
	go func() {
		writers.Wait()
		close(errors)
		var first error
		for err := range errors {
			if first == nil {
				first = err
			}
		}
		done <- first
	}()
	deadline := time.Now().Add(4 * time.Second)
	blockedSince := time.Time{}
	for {
		var stacks bytes.Buffer
		_ = pprof.Lookup("goroutine").WriteTo(&stacks, 2)
		found := false
		for _, g := range strings.Split(stacks.String(), "\n\n") {
			if strings.Contains(g, "datagramQueue).addPartsContext") && strings.Contains(g, "QuicDatagramConn).Write") {
				found = true
				break
			}
		}
		if found {
			if blockedSince.IsZero() {
				blockedSince = time.Now()
			}
			if time.Since(blockedSince) >= 200*time.Millisecond {
				break
			}
		} else {
			blockedSince = time.Time{}
		}
		select {
		case e := <-done:
			t.Fatalf("Writer exited before saturation: %v", e)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("Could not establish the full send queue precondition")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() { relay.drop.Store(false) })
	return relay, a, b, dg, done
}

func TestQUICDatagramCloseCancelsBlockedSendAndPreservesPeer(t *testing.T) {
	relay, a, b, dg, done := saturatedDatagramFixture(t)
	start := time.Now()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Cancelled send returned success")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Logical close left Write blocked in the physical Datagram queue")
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("Logical close did not bound send cancellation")
	}
	if dg.conn.Context().Err() != nil {
		t.Fatal("Closing one channel closed the shared physical connection")
	}
	relay.drop.Store(false)
	payload := []byte("healthy peer after cancelled send")
	_ = b.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := b.Write(payload); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 65535)
	n, err := b.Read(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:n], payload) {
		t.Fatal("Other logical channel did not survive")
	}
}

func TestQUICDatagramWriteDeadlineInterruptsAlreadyBlockedSend(t *testing.T) {
	_, a, _, dg, done := saturatedDatagramFixture(t)
	_ = a.SetWriteDeadline(time.Now().Add(80 * time.Millisecond))
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Expired send returned success")
		}
		if e, ok := err.(net.Error); !ok || !e.Timeout() {
			t.Fatalf("Want timeout, got %T: %v", err, err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Write deadline did not interrupt already blocked Datagram send")
	}
	if dg.conn.Context().Err() != nil {
		t.Fatal("Deadline closed the shared physical connection")
	}
}

func TestQUICDatagramClearedDeadlineKeepsBlockedSendCancellable(t *testing.T) {
	_, a, _, dg, done := saturatedDatagramFixture(t)
	_ = a.SetWriteDeadline(time.Now().Add(80 * time.Millisecond))
	time.Sleep(10 * time.Millisecond)
	_ = a.SetWriteDeadline(time.Time{})
	select {
	case err := <-done:
		t.Fatalf("Cleared deadline still ended writes: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	_ = a.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Close returned success")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Close failed after clearing the write deadline")
	}
	if dg.conn.Context().Err() != nil {
		t.Fatal("Deadline reset closed the shared physical connection")
	}
}
