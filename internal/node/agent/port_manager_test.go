package agent

import (
	"hyperrelay/pkg/protocol"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestRuleRetriesSameConfigurationAfterBindFailure(t *testing.T) {
	occupied, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	port := occupied.Addr().(*net.TCPAddr).Port
	pm := NewPortManager()
	defer pm.CloseAll()
	item := protocol.RuleItem{ID: 1, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "tcp"}
	pm.SyncRules([]protocol.RuleItem{item})
	occupied.Close()
	pm.SyncRules([]protocol.RuleItem{item})
	conn, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal("same configuration was not retried after port became available:", err)
	}
	conn.Close()
}

func TestRuleUnchangedKeepsConnectionPauseClosesIt(t *testing.T) {
	target, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		c, err := target.Accept()
		if err == nil {
			defer c.Close()
			_, _ = io.Copy(c, c)
		}
	}()
	probe, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	pm := NewPortManager()
	pm.directDial = (&net.Dialer{}).DialContext
	defer pm.CloseAll()
	item := protocol.RuleItem{ID: 1, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: target.Addr().(*net.TCPAddr).Port, Protocol: "tcp"}
	result := pm.SyncRules([]protocol.RuleItem{item})
	if result[0].State != "running" {
		t.Fatal(result)
	}
	client, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	roundtrip := func() {
		_ = client.SetDeadline(time.Now().Add(time.Second))
		_, _ = client.Write([]byte("ok"))
		b := make([]byte, 2)
		if _, err := io.ReadFull(client, b); err != nil || string(b) != "ok" {
			t.Fatalf("echo=%q err=%v", b, err)
		}
	}
	roundtrip()
	pm.SyncRules([]protocol.RuleItem{item})
	roundtrip()
	item.Paused = true
	result = pm.SyncRules([]protocol.RuleItem{item})
	if result[0].State != "paused" || result[0].ActivePort != 0 {
		t.Fatal(result)
	}
	_, _ = client.Write([]byte("after"))
	b := make([]byte, 32)
	if n, err := client.Read(b); n > 0 || err == nil {
		t.Fatal("paused rule kept existing connection")
	}
	pm.SyncRules(nil)
	if len(pm.rules) != 0 {
		t.Fatal("deleted paused rule remains")
	}
}

func TestRuleAllProtocolsRollbackPartialStart(t *testing.T) {
	available, occupied := policyListenerPair(t, "", "")
	defer occupied.Close()
	port := occupied.LocalAddr().(*net.UDPAddr).Port
	// Verify TCP was actually available at this UDP port before making the
	// rollback assertion; Windows TCP/UDP exclusions need not share a range.
	available.Close()
	pm := NewPortManager()
	defer pm.CloseAll()
	pm.SyncRules([]protocol.RuleItem{{ID: 1, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "all"}})
	probe, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal("partial TCP listener survived failed UDP startup:", err)
	}
	probe.Close()
}

func TestRuleFailedUpdateRestoresOldListener(t *testing.T) {
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	occupied, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	pm := NewPortManager()
	defer pm.CloseAll()
	old := protocol.RuleItem{ID: 1, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "tcp"}
	pm.SyncRules([]protocol.RuleItem{old})
	changed := old
	changed.ListenPort = occupied.Addr().(*net.TCPAddr).Port
	pm.SyncRules([]protocol.RuleItem{changed})
	conn, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal("failed update did not restore old listener:", err)
	}
	conn.Close()
}
