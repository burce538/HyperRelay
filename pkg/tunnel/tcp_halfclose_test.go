package tunnel

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestTunnelTCPResponseAfterEOF(t *testing.T) {
	for _, protocol := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(protocol, func(t *testing.T) {
			target, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			response := bytes.Repeat([]byte("response-after-eof"), 20000)
			go func() {
				c, err := target.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(4 * time.Second))
				_, _ = io.ReadAll(c)
				_, _ = c.Write(response)
			}()
			var port int
			if protocol == "quic" {
				server := testQUICServer(t, 0, nil)
				if err := server.Start(); err != nil {
					t.Fatal(err)
				}
				defer server.Close()
				port = server.listener.Addr().(*net.UDPAddr).Port
			} else {
				server := testTLSServer(t, 0)
				if err := server.Start(); err != nil {
					t.Fatal(err)
				}
				defer server.Close()
				port = server.listener.Addr().(*net.TCPAddr).Port
			}
			client, err := testNewClient(t, protocol, fmt.Sprintf("127.0.0.1:%d", port), 1)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			conn, err := client.OpenStream("127.0.0.1", target.Addr().(*net.TCPAddr).Port)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
			_, _ = conn.Write([]byte("request"))
			half, ok := conn.(interface{ CloseWrite() error })
			if !ok {
				t.Fatal("stream adapter hides half-close")
			}
			if err := half.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(conn)
			if err != nil || !bytes.Equal(got, response) {
				t.Fatalf("response length=%d want=%d err=%v", len(got), len(response), err)
			}
		})
	}
}
