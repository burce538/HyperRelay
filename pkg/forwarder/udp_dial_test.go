package forwarder

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestUDPHungNewSourcesDoNotBlockEstablishedTrafficOrClose(t *testing.T) {
	var calls atomic.Int32
	blocked := make(chan struct{}, 2)
	f, _ := NewUDPForwarderWithDialer(1, 0, "test:1", func(ctx context.Context, _, _ string) (net.Conn, error) {
		if calls.Add(1) > 1 {
			blocked <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		conn, peer := net.Pipe()
		go func() { defer peer.Close(); _, _ = io.Copy(peer, peer) }()
		return conn, nil
	})
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: f.listener.LocalAddr().(*net.UDPAddr).Port}
	client, _ := net.DialUDP("udp4", nil, addr)
	defer client.Close()
	udpRoundTrip(t, client)
	for i := 0; i < 2; i++ {
		c, _ := net.DialUDP("udp4", nil, addr)
		defer c.Close()
		c.Write([]byte("hang"))
	}
	for i := 0; i < 2; i++ {
		select {
		case <-blocked:
		case <-time.After(time.Second):
			t.Fatal("new sources serialized behind dial")
		}
	}
	udpRoundTrip(t, client)
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close did not cancel in-flight dials")
	}
}
