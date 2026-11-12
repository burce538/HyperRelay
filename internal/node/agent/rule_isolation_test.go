package agent

import (
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
)

func rf02BlockedRule(t *testing.T) (*PortManager, protocol.RuleItem, <-chan struct{}, func()) {
	t.Helper()
	pm := NewPortManager()
	item := protocol.RuleItem{ID: 1, UserID: 7, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "tcp"}
	if r := pm.SyncRules([]protocol.RuleItem{item}); r[0].State != "running" {
		t.Fatal(r)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	pm.rules[item.ID].outboundClose = func() error { close(entered); <-release; return nil }
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); pm.CloseAll() })
	return pm, item, entered, unblock
}

func rf02WaitEntered(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("close did not reach the controlled blocker")
	}
}

func rf02WaitListener(t *testing.T, port int) {
	t.Helper()
	end := time.Now().Add(time.Second)
	for time.Now().Before(end) {
		c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 30*time.Millisecond)
		if err == nil {
			c.Close()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("independent rule did not bind while another close remained blocked")
}

func TestRF02SlowCloseDoesNotHoldRegistryLock(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	item.Paused = true
	done := make(chan struct{})
	go func() { pm.SyncRules([]protocol.RuleItem{item}); close(done) }()
	rf02WaitEntered(t, entered)
	read := make(chan int, 1)
	go func() { _, total := pm.diagnosticRules(); read <- total }()
	select {
	case total := <-read:
		if total == 0 {
			t.Fatal("retiring instance disappeared before actual close")
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("blocked close held the registry/diagnostic lock")
	}
	select {
	case <-done:
		t.Fatal("unfinished close was reported complete")
	default:
	}
	unblock()
	<-done
}

func TestRF02SlowRuleDoesNotBlockIndependentSameUserRule(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	item.Paused = true
	other := item
	other.ID = 2
	other.Paused = false
	other.ListenPort = policyFreePort(t)
	done := make(chan struct{})
	go func() { pm.SyncRules([]protocol.RuleItem{item, other}); close(done) }()
	rf02WaitEntered(t, entered)
	rf02WaitListener(t, other.ListenPort)
	unblock()
	<-done
}

func TestRF02CloseAllDoesNotRetireForeignPool(t *testing.T) {
	identity, peer := tunnel.NewIdentity(), tunnel.NewIdentity()
	client, release, err := tunnel.GlobalSharedManager.AcquireSecureClient("quic", "127.0.0.1:9", 1, &tunnel.ClientSecurity{Identity: identity, Peer: peer.PublicKey()}, "rf02-foreign", tunnel.ClientOptions{DisablePrewarm: true})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	id := client.(interface{ DiagnosticPoolID() uint64 }).DiagnosticPoolID()
	NewPortManager().CloseAll()
	pools, _ := tunnel.GlobalSharedManager.Diagnostics()
	for _, pool := range pools {
		if pool.ID == id {
			return
		}
	}
	t.Fatal("closing an unrelated port manager retired another owner's physical pool")
}

func TestRF02UserBudgetChangeWaitsForOldConsumers(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	item.UserLimits.ConnectionLimit = 1
	sameUser := item
	sameUser.ID, sameUser.ListenPort = 2, policyFreePort(t)
	unrelated := item
	unrelated.ID, unrelated.UserID, unrelated.ListenPort = 3, 8, policyFreePort(t)
	done := make(chan []protocol.RuleApplyResult, 1)
	go func() { done <- pm.SyncRules([]protocol.RuleItem{item, sameUser, unrelated}) }()
	rf02WaitEntered(t, entered)
	rf02WaitListener(t, unrelated.ListenPort)
	pm.mu.RLock()
	a, b := pm.rules[item.ID], pm.rules[sameUser.ID]
	pm.mu.RUnlock()
	if a != nil || b != nil {
		t.Fatal("new user budget started before old consumer finished closing")
	}
	unblock()
	for _, r := range <-done {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	if pm.userPolicies[7].policy.ActiveConnections() != 0 {
		t.Fatal("old consumer leases entered new budget")
	}
}

func TestRF02PortOwnershipWaitsForActualRetirement(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	reuse := item
	reuse.ID, reuse.UserID = 2, 8
	unrelated := reuse
	unrelated.ID, unrelated.ListenPort = 3, policyFreePort(t)
	done := make(chan []protocol.RuleApplyResult, 1)
	go func() { done <- pm.SyncRules([]protocol.RuleItem{reuse, unrelated}) }()
	rf02WaitEntered(t, entered)
	rf02WaitListener(t, unrelated.ListenPort)
	pm.mu.RLock()
	early := pm.rules[reuse.ID]
	pm.mu.RUnlock()
	if early != nil {
		t.Fatal("port transferred before old owner actually retired")
	}
	unblock()
	for _, r := range <-done {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	rf02WaitListener(t, reuse.ListenPort)
}

func TestRF02PortSwapRetiresBothOwnersFirst(t *testing.T) {
	pm := NewPortManager()
	defer pm.CloseAll()
	a := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "tcp"}
	b := a
	b.ID, b.ListenPort = 2, policyFreePort(t)
	for _, r := range pm.SyncRules([]protocol.RuleItem{a, b}) {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	a.ListenPort, b.ListenPort = b.ListenPort, a.ListenPort
	for _, r := range pm.SyncRules([]protocol.RuleItem{a, b}) {
		if r.State != "running" || r.RolledBack {
			t.Fatal("swap did not converge", r)
		}
	}
}

func TestRF02DuplicateSnapshotDoesNotTouchRunningRule(t *testing.T) {
	pm := NewPortManager()
	defer pm.CloseAll()
	item := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "tcp"}
	pm.SyncRules([]protocol.RuleItem{item})
	before := pm.rules[item.ID]
	for _, r := range pm.SyncRules([]protocol.RuleItem{item, item}) {
		if r.State != "failed" || !r.RolledBack {
			t.Fatal(r)
		}
	}
	if pm.rules[item.ID] != before {
		t.Fatal("malformed snapshot replaced the running instance")
	}
}
