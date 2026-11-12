package forwarder

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestTCPForwarderResponseAfterClientEOF(t *testing.T) {
	for _, speed := range []int64{0, 125000} {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		response := bytes.Repeat([]byte("final-response"), 20000)
		go func() {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(4 * time.Second))
			_, _ = io.ReadAll(c)
			_, _ = c.Write(response)
		}()
		fwd := NewTCPForwarderWithLimits(1, 0, listener.Addr().String(), nil, 0, 0, speed)
		if err := fwd.Start(nil); err != nil {
			t.Fatal(err)
		}
		client, err := net.DialTCP("tcp4", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: fwd.listener.Addr().(*net.TCPAddr).Port})
		if err != nil {
			t.Fatal(err)
		}
		_ = client.SetDeadline(time.Now().Add(4 * time.Second))
		_, _ = client.Write([]byte("request"))
		_ = client.CloseWrite()
		got, err := io.ReadAll(client)
		client.Close()
		fwd.Close()
		listener.Close()
		if err != nil || !bytes.Equal(got, response) {
			t.Errorf("speed=%d response length=%d want=%d err=%v", speed, len(got), len(response), err)
		}
	}
}

func TestTCPForwarderAllowsUploadAfterServerEOF(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	result := make(chan []byte, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(4 * time.Second))
		_, _ = c.Write([]byte("banner"))
		_ = c.(*net.TCPConn).CloseWrite()
		data, _ := io.ReadAll(c)
		result <- data
	}()
	fwd := NewTCPForwarder(1, 0, listener.Addr().String())
	if err := fwd.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer fwd.Close()
	client, err := net.DialTCP("tcp4", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: fwd.listener.Addr().(*net.TCPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(4 * time.Second))
	banner, err := io.ReadAll(client)
	if err != nil || string(banner) != "banner" {
		t.Fatalf("banner=%q err=%v", banner, err)
	}
	_, _ = client.Write([]byte("upload-after-server-fin"))
	_ = client.CloseWrite()
	select {
	case got := <-result:
		if string(got) != "upload-after-server-fin" {
			t.Fatalf("upload=%q", got)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("upload after server EOF did not finish")
	}
}
