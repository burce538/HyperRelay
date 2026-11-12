package forwarder

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

type billingWriteConn struct {
	net.Conn
	n   int
	err error
}

func (c billingWriteConn) Write(b []byte) (int, error) { return c.n, c.err }

func TestBillingTCPCountsPartialDestinationWrite(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	for _, n := range []int{0, 3, 7} {
		var total uint64
		counter := NewWriteCountingConn(billingWriteConn{left, n, io.ErrClosedPipe}, func(n uint64) { total += n })
		written, e := counter.Write([]byte("payload"))
		if e == nil || written != n || total != uint64(n) {
			t.Fatal(n, written, e, total)
		}
	}
}

func TestBillingTCPDuplexAndProxyHeaders(t *testing.T) {
	for _, mode := range []string{"upload", "download", "echo", "proxy_headers"} {
		t.Run(mode, func(t *testing.T) {
			target, _ := net.Listen("tcp4", "127.0.0.1:0")
			defer target.Close()
			request := bytes.Repeat([]byte("x"), 10003)
			response := bytes.Repeat([]byte("y"), 13007)
			if mode == "upload" {
				response = nil
			}
			if mode == "download" {
				request = nil
			}
			targetDone := make(chan struct{})
			go func() {
				defer close(targetDone)
				c, e := target.Accept()
				if e != nil {
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				reader := bufio.NewReader(c)
				if mode == "proxy_headers" {
					line, e := reader.ReadString('\n')
					if e != nil || !bytes.HasPrefix([]byte(line), []byte("PROXY ")) {
						return
					}
				}
				_, _ = io.ReadAll(reader)
				_, _ = c.Write(response)
			}()
			accept, send := 0, 0
			if mode == "proxy_headers" {
				accept, send = 1, 1
			}
			f := NewTCPForwarderWithAllOptions(1, 0, target.Addr().String(), nil, 0, 0, 0, nil, accept, send)
			var total atomic.Uint64
			if e := f.Start(func(_ uint, n uint64) { total.Add(n) }); e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			c, e := net.DialTCP("tcp4", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: f.listener.Addr().(*net.TCPAddr).Port})
			if e != nil {
				t.Fatal(e)
			}
			c.SetDeadline(time.Now().Add(3 * time.Second))
			if accept > 0 {
				io.WriteString(c, "PROXY TCP4 192.0.2.1 192.0.2.2 12345 443\r\n")
			}
			_, _ = c.Write(request)
			_ = c.CloseWrite()
			data, e := io.ReadAll(c)
			c.Close()
			f.Close()
			<-targetDone
			if e != nil || !bytes.Equal(data, response) || total.Load() != uint64(len(request)+len(response)) {
				t.Fatalf("payload=%d count=%d want=%d error=%v", len(data), total.Load(), len(request)+len(response), e)
			}
		})
	}
}

func TestBillingUDPShortWriteFailureAndQueuedDropsNotCharged(t *testing.T) {
	for _, mode := range []string{"short_write", "write_error", "dial_error", "queued_drop"} {
		t.Run(mode, func(t *testing.T) {
			dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
				if mode == "queued_drop" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				if mode == "dial_error" {
					return nil, errors.New("test dial failure")
				}
				c, p := net.Pipe()
				go func() { defer p.Close(); io.Copy(io.Discard, p) }()
				if mode == "short_write" {
					return billingWriteConn{c, 2, nil}, nil
				}
				return billingWriteConn{c, 0, io.ErrClosedPipe}, nil
			}
			f, _ := NewUDPForwarderWithDialer(1, 0, "test:1", dial)
			f.queueDepth = 1
			var total atomic.Uint64
			if e := f.Start(func(_ uint, n uint64) { total.Add(n) }); e != nil {
				t.Fatal(e)
			}
			c := udpPolicyClient(t, f, "127.0.0.1")
			for i := 0; i < 20; i++ {
				c.Write([]byte("payload"))
			}
			until := time.Now().Add(time.Second)
			for time.Now().Before(until) {
				stats := f.Stats()
				if stats.DialErrors+stats.WriteErrors+stats.QueueDrops > 0 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			f.Close()
			if total.Load() != 0 {
				t.Fatal("unsuccessful datagram charged", total.Load())
			}
		})
	}
}

func TestBillingUDPDuplexKnownBytes(t *testing.T) {
	target := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
	var total atomic.Uint64
	if e := f.Start(func(_ uint, n uint64) { total.Add(n) }); e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	c := udpPolicyClient(t, f, "127.0.0.1")
	data := bytes.Repeat([]byte("x"), 1400)
	c.SetDeadline(time.Now().Add(time.Second))
	c.Write(data)
	got := make([]byte, 2000)
	n, e := c.Read(got)
	f.Close()
	if e != nil || n != len(data) || total.Load() != 2800 {
		t.Fatal(n, e, total.Load())
	}
}

func TestBillingUDPFailedReturnIsNotCharged(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	f, _ := NewUDPForwarderWithDialer(1, 0, "test:1", func(context.Context, string, string) (net.Conn, error) { return left, nil })
	var total atomic.Uint64
	if e := f.Start(func(_ uint, n uint64) { total.Add(n) }); e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	c := udpPolicyClient(t, f, "127.0.0.1")
	c.Write([]byte("request"))
	b := make([]byte, 7)
	if _, e := io.ReadFull(right, b); e != nil {
		t.Fatal(e)
	}
	until := time.Now().Add(time.Second)
	for total.Load() != 7 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	// Force the actual client-facing WriteToUDP to fail while upstream Read succeeds.
	f.listener.Close()
	_, _ = right.Write([]byte("response"))
	until = time.Now().Add(time.Second)
	for f.Stats().WriteErrors == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	f.Close()
	if total.Load() != 7 || f.Stats().WriteErrors == 0 {
		t.Fatal("failed response billed", total.Load(), f.Stats())
	}
}
