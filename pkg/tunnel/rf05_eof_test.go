package tunnel

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestRF05TLSCleanEOFCyclesKeepSharedPhysicalSession(t *testing.T) {
	response := bytes.Repeat([]byte("rf05-eof"), 8192)
	newTarget := func(echo bool) net.Listener {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					c.SetDeadline(time.Now().Add(10 * time.Second))
					if echo {
						io.Copy(c, c)
					} else {
						_, err := io.ReadAll(c)
						if err == nil {
							c.Write(response)
						}
					}
				}()
			}
		}()
		return l
	}
	target, siblingTarget := newTarget(false), newTarget(true)
	server := testTLSServer(t, 0)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := testNewClient(t, "tls_simple", fmt.Sprintf("127.0.0.1:%d", server.listener.Addr().(*net.TCPAddr).Port), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Freeze both authorized targets before any live stream. The generic
	// fixture helper adds targets lazily, which intentionally revokes streams
	// when the grant fingerprint changes; that is not an EOF isolation test.
	fixture := client.(*fixtureClient)
	fixture.authorize("127.0.0.1", siblingTarget.Addr().(*net.TCPAddr).Port)
	fixture.authorize("127.0.0.1", target.Addr().(*net.TCPAddr).Port)
	client = fixture.Client
	sibling, err := client.OpenStream("127.0.0.1", siblingTarget.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	defer sibling.Close()
	pool := client.(*MultiSessionPool)
	physical := func() Session { pool.sessionMus[0].Lock(); defer pool.sessionMus[0].Unlock(); return pool.sessions[0] }
	before := physical()
	pingSibling := func() {
		t.Helper()
		sibling.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := sibling.Write([]byte("healthy")); err != nil {
			t.Fatal("sibling write", err)
		}
		var got [7]byte
		if _, err := io.ReadFull(sibling, got[:]); err != nil || string(got[:]) != "healthy" {
			t.Fatal("sibling stopped during another stream EOF", err)
		}
	}
	const cycles = 100
	for i := 0; i < cycles; i++ {
		conn, err := client.OpenStream("127.0.0.1", target.Addr().(*net.TCPAddr).Port)
		if err != nil {
			t.Fatal(i, err)
		}
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err = conn.Write([]byte("request")); err == nil {
			err = conn.(interface{ CloseWrite() error }).CloseWrite()
		}
		if err != nil {
			conn.Close()
			t.Fatal(i, err)
		}
		got, readErr := io.ReadAll(conn)
		conn.Close()
		if readErr != nil || !bytes.Equal(got, response) {
			t.Fatalf("cycle=%d len=%d want=%d err=%v", i, len(got), len(response), readErr)
		}
		if i%10 == 0 {
			pingSibling()
		}
	}
	pingSibling()
	if before == nil || physical() != before || before.IsClosed() {
		t.Fatal("EOF closed/replaced the healthy physical session")
	}
	t.Logf("RF05_TLS_EOF cycles=%d bytes_per_response=%d physical_session_reused=true sibling_healthy=true", cycles, len(response))
}
