package agent

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
)

func startAgentEcho(t *testing.T, tag string) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 1024)
				n, err := conn.Read(buf)
				if err != nil || n == 0 {
					return
				}
				_, _ = conn.Write([]byte(tag + ":" + string(buf[:n])))
			}(c)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

func TestPortManager_SyncRules_SharedPortTLSInbound_And_PlainTransition(t *testing.T) {
	hostA, portA := startAgentEcho(t, "A")
	hostB, portB := startAgentEcho(t, "B")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	sharedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	pm := NewPortManager()
	pm.directDial = (&net.Dialer{}).DialContext
	t.Cleanup(pm.CloseAll)

	ruleA := protocol.RuleItem{
		ID: 101, Name: "tls-a", ListenPort: sharedPort, PublicPort: 30443, Protocol: "tcp",
		TargetHost: hostA, TargetPort: portA, Targets: []string{fmt.Sprintf("%s:%d", hostA, portA)},
		TLSInbound: []protocol.TLSInboundConfig{{SNI: "baidu.com", ALPN: []string{"http/1.1"}}},
	}
	ruleB := protocol.RuleItem{
		ID: 102, Name: "tls-b", ListenPort: sharedPort, PublicPort: 30443, Protocol: "tcp",
		TargetHost: hostB, TargetPort: portB, Targets: []string{fmt.Sprintf("%s:%d", hostB, portB)},
		TLSInbound: []protocol.TLSInboundConfig{{SNI: "cloudflare.com", ALPN: []string{"h2"}}},
	}

	// 1. Sync BOTH shared-port TLS rules simultaneously
	res := pm.SyncRules([]protocol.RuleItem{ruleA, ruleB})
	for _, r := range res {
		if r.State != "running" {
			t.Fatalf("expected running for rule #%d, got %+v", r.RuleID, r)
		}
	}

	probeTLS := func(sni, alpn string) (string, error) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", sharedPort), &tls.Config{
			ServerName: sni, InsecureSkipVerify: true, NextProtos: []string{alpn},
		})
		if err != nil {
			return "", err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := conn.Write([]byte("ping")); err != nil {
			return "", err
		}
		buf := make([]byte, 64)
		n, err := conn.Read(buf)
		if err != nil && err != io.EOF {
			return "", err
		}
		return string(buf[:n]), nil
	}

	if got, err := probeTLS("baidu.com", "http/1.1"); err != nil || got != "A:ping" {
		t.Fatalf("ruleA failed: got=%q err=%v", got, err)
	}
	if got, err := probeTLS("cloudflare.com", "h2"); err != nil || got != "B:ping" {
		t.Fatalf("ruleB failed: got=%q err=%v", got, err)
	}

	// 2. Remove ruleB in next sync -> ruleA continues working on sharedPort!
	res = pm.SyncRules([]protocol.RuleItem{ruleA})
	if len(res) != 1 || res[0].State != "running" {
		t.Fatalf("expected ruleA still running, got %+v", res)
	}
	if got, err := probeTLS("baidu.com", "http/1.1"); err != nil || got != "A:ping" {
		t.Fatalf("ruleA after ruleB removal failed: got=%q err=%v", got, err)
	}
	if _, err := probeTLS("cloudflare.com", "h2"); err == nil {
		t.Fatalf("expected removed ruleB SNI rejected")
	}

	// 3. Replace TLS ruleA with a plain TCP ruleC on the EXACT same port in one sync batch
	ruleC := protocol.RuleItem{
		ID: 103, Name: "plain-c", ListenPort: sharedPort, Protocol: "tcp",
		TargetHost: hostB, TargetPort: portB, Targets: []string{fmt.Sprintf("%s:%d", hostB, portB)},
	}
	res = pm.SyncRules([]protocol.RuleItem{ruleC})
	if len(res) != 1 || res[0].State != "running" {
		t.Fatalf("expected plain ruleC running after TLS->plain handoff, got %+v", res)
	}
	plainConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", sharedPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial plain ruleC: %v", err)
	}
	defer plainConn.Close()
	_, _ = plainConn.Write([]byte("raw"))
	buf := make([]byte, 64)
	n, _ := plainConn.Read(buf)
	if string(buf[:n]) != "B:raw" {
		t.Fatalf("expected B:raw from plain ruleC, got %q", string(buf[:n]))
	}
}
