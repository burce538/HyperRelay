//go:build rustinterop

package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
)

func rustTestKey(t *testing.T, binary string) (string, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "identity.pk8")
	out, err := exec.CommandContext(t.Context(), binary, "keygen", file).CombinedOutput()
	if err != nil {
		t.Fatalf("keygen: %v, %s", err, out)
	}
	return file, strings.TrimSpace(string(out))
}

func rustTestRole(t *testing.T, binary string, args ...string) string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); _ = cmd.Wait() })
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	select {
	case line := <-ready:
		addr, ok := strings.CutPrefix(line, "ready ")
		if !ok {
			t.Fatalf("%s failed before ready: %q", args[0], line)
		}
		return addr
	case <-time.After(12 * time.Second):
		t.Fatalf("%s startup timed out", args[0])
		return ""
	}
}

func TestRustQUICInterop(t *testing.T) {
	binary := os.Getenv("NYANPASS_RUST_NODE")
	if binary == "" {
		t.Fatal("set NYANPASS_RUST_NODE to the absolute path of the Rust binary")
	}
	for _, ingress := range []string{"go", "rust"} {
		for _, egress := range []string{"go", "rust"} {
			t.Run(ingress+"-to-"+egress, func(t *testing.T) {
				target, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = target.Close() })
				request := bytes.Repeat([]byte("ingress payload"), 8192)
				response := bytes.Repeat([]byte("response after FIN"), 16384)
				var dials atomic.Int32
				go func() {
					for {
						socket, err := target.Accept()
						if err != nil {
							return
						}
						dials.Add(1)
						go func() {
							defer socket.Close()
							_ = socket.SetDeadline(time.Now().Add(5 * time.Second))
							got, err := io.ReadAll(io.LimitReader(socket, int64(len(request)+1)))
							if err == nil && bytes.Equal(got, request) {
								_, _ = socket.Write(response)
							}
						}()
					}
				}()

				goID := NewIdentity()
				ingressPub := goID.PublicKey()
				var ingressFile string
				if ingress == "rust" {
					ingressFile, ingressPub = rustTestKey(t, binary)
				}

				var remote, egressPub string
				if egress == "go" {
					server := testQUICServer(t, 0, nil)
					policy := protocol.TunnelPolicy{LeaseUntil: time.Now().Add(time.Minute).Unix(),
						Grants: []protocol.TunnelGrant{{Scope: 7, Peer: ingressPub, Protocol: "tcp", Targets: []string{target.Addr().String()}}}}
					if !server.security.Apply(policy).Ready {
						t.Fatal("Go policy not ready")
					}
					if err := server.Start(); err != nil {
						t.Fatal(err)
					}
					port := server.listener.Addr().(*net.UDPAddr).Port
					remote = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
					egressPub = server.security.Identity.PublicKey()
				} else {
					key, pub := rustTestKey(t, binary)
					egressPub = pub
					remote = rustTestRole(t, binary, "egress", "127.0.0.1:0", target.Addr().String(), "7", key, ingressPub)
				}

				var open func() (net.Conn, error)
				port := target.Addr().(*net.TCPAddr).Port
				if ingress == "go" {
					client, err := NewClient("quic", remote, DefaultPoolSize, &ClientSecurity{Identity: goID, Peer: egressPub, DefaultScope: 7})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = client.Close() })
					open = func() (net.Conn, error) { return client.OpenStream("127.0.0.1", port) }
					// A signed request with a different scope or target must not reach the target.
					for _, denial := range []struct {
						scope uint
						port  int
					}{{8, port}, {7, port%65535 + 1}} {
						bad, err := client.OpenStreamContext(WithScope(t.Context(), denial.scope), "127.0.0.1", denial.port)
						if err == nil {
							bad.Close()
							t.Fatal("unauthorized stream accepted")
						}
						if !errors.Is(err, ErrTunnelAuthorization) {
							t.Fatalf("expected authorization rejection: %v", err)
						}
					}
				} else {
					listen := rustTestRole(t, binary, "ingress", "127.0.0.1:0", remote, target.Addr().String(), "7", ingressFile, egressPub)
					open = func() (net.Conn, error) { return net.DialTimeout("tcp", listen, 5*time.Second) }
				}
				for i := 0; i < DefaultPoolSize*2; i++ {
					conn, err := open()
					if err != nil {
						t.Fatal(err)
					}
					func() {
						defer conn.Close()
						_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
						if _, err := conn.Write(request); err != nil {
							t.Fatal(err)
						}
						if err := conn.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
							t.Fatal(err)
						}
						got, err := io.ReadAll(conn)
						if err != nil || !bytes.Equal(got, response) {
							t.Fatalf("response after FIN: got %d bytes: %v", len(got), err)
						}
					}()
				}
				if got, want := dials.Load(), int32(DefaultPoolSize*2); got != want {
					t.Fatalf("target connections = %d, want %d", got, want)
				}
			})
		}
	}
}
