package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// Keep the server probe much shorter than the 10s periodic heartbeat so the
// initial-frame requirement is deterministic rather than a timer race.
func TestFollowupHTTPFirstFramePrecedesProbe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	result := make(chan error, 4)
	go func() {
		for i := 0; i < 4; i++ {
			c, err := ln.Accept()
			if err != nil {
				result <- err
				continue
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
				var h [8]byte
				_, err := io.ReadFull(c, h[:])
				if err == nil && h != [8]byte{1, 3, 0, 0, 0, 0, 0, 0} {
					err = fmt.Errorf("not a legal initial smux v1 NOP: %x", h)
				}
				result <- err
			}(c)
		}
	}()
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		s, err := DialHTTPPlaintext(ctx, ln.Addr().String(), i)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
	}
	for i := 0; i < 4; i++ {
		if err := <-result; err != nil {
			t.Errorf("slot %d initial frame: %v", i, err)
		}
	}
}

// Exercise the production 10s probe / 10s keepalive settings with no business
// stream at all, then confirm that all original physical sessions survive.
func TestFollowupHTTPFourIdleSessionsSurviveProbe(t *testing.T) {
	port := testTunnelServer(t, "http", nil)
	sessions := make([]Session, 4)
	for i := range sessions {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		s, err := DialHTTPPlaintext(ctx, fmt.Sprintf("127.0.0.1:%d", port), i)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		sessions[i] = s
	}
	time.Sleep(EstablishmentTimeout + 250*time.Millisecond)
	for i, s := range sessions {
		if s.IsClosed() {
			t.Errorf("idle physical slot %d closed near probe/keepalive boundary", i)
		}
	}
}
