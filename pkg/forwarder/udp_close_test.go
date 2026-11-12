package forwarder

import (
	"net"
	"hyperrelay/pkg/pool"
	"sync"
	"testing"
	"time"
)

func TestUDPForwarderConcurrentClose(t *testing.T) {
	target, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := target.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = target.WriteToUDP(buf[:n], addr)
		}
	}()
	for round := 0; round < 50; round++ {
		fwd, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
		if err := fwd.Start(nil); err != nil {
			t.Fatal(err)
		}
		port := fwd.listener.LocalAddr().(*net.UDPAddr).Port
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
				if err != nil {
					t.Error(err)
					return
				}
				defer c.Close()
				for j := 0; j < 256; j++ {
					_, _ = c.Write([]byte("concurrent-close-payload"))
				}
			}()
		}
		time.Sleep(time.Millisecond)
		if err := fwd.Close(); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
	}
}

func TestUDPSessionCloseDrainsBlockedWriter(t *testing.T) {
	writer, peer := net.Pipe()
	defer peer.Close()
	s := &UDPSession{targetConn: writer, sendQueue: make(chan queuedPacket, 8)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for packet := range s.sendQueue {
			_, _ = s.targetConn.Write(packet.packet.Bytes())
			packet.packet.Release()
		}
	}()
	for i := 0; i < 8; i++ {
		packet, ok := pool.BorrowPacket(64)
		if !ok {
			t.Fatal("packet allocation failed")
		}
		if !s.enqueuePacket(queuedPacket{packet: packet}) {
			packet.Release()
			t.Fatal("unexpected queue rejection")
		}
	}
	s.Close()
	s.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("writer did not exit after Close")
	}
	if len(s.sendQueue) != 0 {
		t.Fatal("queued buffers were not drained")
	}
	packet, _ := pool.BorrowPacket(64)
	defer packet.Release()
	if s.enqueuePacket(queuedPacket{packet: packet}) {
		t.Fatal("closed session accepted another buffer")
	}
}
