package forwarder

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestP0_AcceptProxyProtocolAsyncNoStallAndNoDialOnInvalid(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	var dials atomic.Int32
	engine := NewStreamEngine(StreamEngineConfig{
		RuleID:              101,
		TargetAddr:          echoLn.Addr().String(),
		AcceptProxyProtocol: 1,
		ProxyHeaderTimeout:  300 * time.Millisecond,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials.Add(1)
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	})
	defer engine.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			engine.Admit(c, nil)
		}
	}()

	// 1. Open a silent connection that sends 0 bytes.
	silent, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	// 2. Immediately open a valid PROXY connection; accept loop must NOT stall behind silent client.
	start := time.Now()
	valid, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer valid.Close()
	_ = valid.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := valid.Write([]byte("PROXY TCP4 198.51.100.10 127.0.0.1 12345 443\r\nhello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(valid, buf); err != nil {
		t.Fatalf("valid PROXY connection failed: %v", err)
	}
	if string(buf) != "hello" {
		t.Fatalf("unexpected echo %q", string(buf))
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("accept loop appears stalled by silent client: took %v", elapsed)
	}

	// 3. Send a malformed non-PROXY connection; backend must NOT be dialed.
	bad, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = bad.Write([]byte("NOT-A-PROXY-HEADER\r\n"))
	bad.Close()

	// Wait past silent header timeout; total backend dials must remain exactly 1 (only the valid connection).
	time.Sleep(450 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected exactly 1 backend dial (silent & malformed must not dial), got %d", got)
	}
}

func TestP0_AcceptProxyProtocolRejectsUntrustedSource(t *testing.T) {
	var dials atomic.Int32
	engine := NewStreamEngine(StreamEngineConfig{
		RuleID:              102,
		TargetAddr:          "127.0.0.1:9",
		AcceptProxyProtocol: 1,
		TrustedProxyCIDRs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		ProxyHeaderTimeout:  300 * time.Millisecond,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials.Add(1)
			return nil, io.EOF
		},
	})
	defer engine.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			engine.Admit(c, nil)
		}
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("PROXY TCP4 198.51.100.10 127.0.0.1 12345 443\r\nhello"))
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := conn.Read(b[:]); err == nil {
		t.Fatal("expected untrusted PROXY peer to be closed")
	}
	if dials.Load() != 0 {
		t.Fatalf("expected 0 backend dials for untrusted PROXY peer, got %d", dials.Load())
	}
}

func TestP1_OutboundToTCPAddrSkipsPlaceholders(t *testing.T) {
	for _, placeholder := range []net.Addr{
		&net.TCPAddr{},
		&net.TCPAddr{IP: net.IPv4zero, Port: 0},
		&net.TCPAddr{IP: net.IPv6unspecified, Port: 443},
	} {
		got := toTCPAddr(placeholder, "198.51.100.2:443")
		tcp, ok := got.(*net.TCPAddr)
		if !ok || tcp == nil || tcp.IP.String() != "198.51.100.2" || tcp.Port != 443 {
			t.Fatalf("placeholder %v should fall back to 198.51.100.2:443, got %v", placeholder, got)
		}
	}
	if got := toTCPAddr(&net.TCPAddr{}, "example.com:443"); got != nil {
		t.Fatalf("expected non-numeric fallback to return nil without blocking DNS, got %v", got)
	}
}

func TestP1_IPHashNonNegativeAcrossClients(t *testing.T) {
	lb := NewLoadBalancer("ip_hash", []string{"1.1.1.1:443", "8.8.8.8:443", "9.9.9.9:443"})
	for i := 0; i < 200; i++ {
		addr := &net.TCPAddr{IP: net.ParseIP(fmt.Sprintf("203.0.113.%d", i%255)), Port: 1000 + i}
		target, idx := lb.SelectTarget(addr)
		if target == "" || idx < 0 || idx >= 3 {
			t.Fatalf("invalid ip_hash selection: target=%q idx=%d", target, idx)
		}
	}
}

func TestP2_TCPFailoverCooldownSkipsDeadPrimary(t *testing.T) {
	lb := NewLoadBalancer("failover", []string{"198.51.100.1:443", "198.51.100.2:443"})
	var primaryAttempts, backupAttempts atomic.Int32
	dialer := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "198.51.100.1:443" {
			primaryAttempts.Add(1)
			return nil, fmt.Errorf("connect timeout")
		}
		backupAttempts.Add(1)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}

	c1, target1, err := lb.DialWithFailover(context.Background(), dialer, nil)
	if err != nil || target1 != "198.51.100.2:443" {
		t.Fatalf("first failover dial failed: target=%q err=%v", target1, err)
	}
	c1.Close()
	if primaryAttempts.Load() != 1 || backupAttempts.Load() != 1 {
		t.Fatalf("expected 1 primary + 1 backup attempt, got %d/%d", primaryAttempts.Load(), backupAttempts.Load())
	}

	// Second dial during cooldown must skip dead primary immediately.
	c2, target2, err := lb.DialWithFailover(context.Background(), dialer, nil)
	if err != nil || target2 != "198.51.100.2:443" {
		t.Fatalf("second failover dial failed: target=%q err=%v", target2, err)
	}
	c2.Close()
	if primaryAttempts.Load() != 1 || backupAttempts.Load() != 2 {
		t.Fatalf("expected dead primary to be skipped during cooldown, got primary=%d backup=%d", primaryAttempts.Load(), backupAttempts.Load())
	}
}

func TestP2_HTTPOutboundProxyOwnedByProviderOwner(t *testing.T) {
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	go func() {
		for {
			c, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				_, _ = io.Copy(io.Discard, br)
			}(c)
		}
	}()

	od, err := NewOutboundDialer("http", "http://"+proxyLn.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := od.Dial(context.Background(), "tcp", "1.1.1.1:443")
	if err != nil {
		t.Fatalf("HTTP proxy dial failed: %v", err)
	}
	readDone := make(chan error, 1)
	go func() {
		var b [1]byte
		_, rErr := conn.Read(b[:])
		readDone <- rErr
	}()

	// Closing OutboundDialer must close active HTTP proxy connections via providerOwner.
	if err := od.Close(); err != nil {
		t.Fatalf("OutboundDialer.Close failed: %v", err)
	}
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
		t.Fatal("active HTTP proxy connection was not closed when OutboundDialer closed")
	}
	if _, err := od.Dial(context.Background(), "tcp", "1.1.1.1:443"); err == nil {
		t.Fatal("expected dial after OutboundDialer.Close to fail")
	}
}
