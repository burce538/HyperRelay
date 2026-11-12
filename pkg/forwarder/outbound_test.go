package forwarder

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOutboundCONNECTEagerBufferedAndIndependentLifetime(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	observed := make(chan bool, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		request, e := http.ReadRequest(bufio.NewReader(c))
		if e != nil {
			observed <- false
			return
		}
		observed <- request.Method == "CONNECT" && request.Host == "example.test:443" && request.Header.Get("Proxy-Authorization") == "Basic dXNlcjpwYXNz"
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\nbanner")
		_, _ = io.Copy(c, c)
	}()
	provider, err := NewOutboundDialer("http", "http://user:pass@"+listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c, err := provider.Dial(ctx, "tcp", "example.test:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cancel()
	if !<-observed {
		t.Fatal("CONNECT target/auth not sent before Dial returned")
	}
	_ = c.SetDeadline(time.Now().Add(time.Second))
	data := make([]byte, 6)
	if _, err := io.ReadFull(c, data); err != nil || string(data) != "banner" {
		t.Fatalf("buffered banner: %q %v", data, err)
	}
	_, _ = c.Write([]byte("echo"))
	data = make([]byte, 4)
	if _, err := io.ReadFull(c, data); err != nil || string(data) != "echo" {
		t.Fatalf("dial cancellation killed established stream: %q %v", data, err)
	}
}

func TestOutboundHandshakesRespectCancellation(t *testing.T) {
	for _, scheme := range []string{"http", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			listener, _ := net.Listen("tcp", "127.0.0.1:0")
			defer listener.Close()
			done := make(chan struct{})
			go func() {
				c, e := listener.Accept()
				if e == nil {
					defer c.Close()
					_, _ = io.Copy(io.Discard, c)
				}
				close(done)
			}()
			provider, e := NewOutboundDialer(scheme, scheme+"://"+listener.Addr().String())
			if e != nil {
				t.Fatal(e)
			}
			defer provider.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			started := time.Now()
			c, e := provider.Dial(ctx, "tcp", "example.test:443")
			if c != nil {
				c.Close()
			}
			if e == nil || time.Since(started) > time.Second {
				t.Fatalf("handshake escaped deadline: %v", e)
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("cancelled raw socket leaked")
			}
		})
	}
}

func TestOutboundHTTPSVerifiesCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer server.Close()
	provider, e := NewOutboundDialer("https", server.URL)
	if e != nil {
		t.Fatal(e)
	}
	c, e := provider.Dial(context.Background(), "tcp", "example.test:443")
	if c != nil {
		c.Close()
	}
	if e == nil {
		t.Fatal("untrusted proxy certificate accepted")
	}
}

func TestOutboundInvalidAndUnsupportedNeverExposeCredentials(t *testing.T) {
	for _, link := range []string{"unknown://user:secret@host:123", "http://user:secret@host:99999", "http://user:secret@host/path", "http://user:secret@host?insecure=true"} {
		_, e := NewOutboundDialer("", link)
		if e == nil || strings.Contains(e.Error(), "secret") || strings.Contains(e.Error(), "user") {
			t.Fatalf("invalid config or leaked credential: %v", e)
		}
	}
	provider, e := NewOutboundDialer("http", "http://user:secret@127.0.0.1:9")
	if e != nil {
		t.Fatal(e)
	}
	for _, network := range []string{"tcp", "udp"} {
		c, e := provider.Dial(context.Background(), network, "127.0.0.1:1")
		if c != nil {
			c.Close()
		}
		if e == nil || strings.Contains(e.Error(), "secret") {
			t.Fatalf("failed proxy escaped: %v", e)
		}
	}
}
