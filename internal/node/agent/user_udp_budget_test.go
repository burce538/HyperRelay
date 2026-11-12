package agent

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/protocol"
)

func TestRF03StagedUserUDPByteBudgetWiringAndIdentity(t *testing.T) {
	pm := NewPortManager()
	pm.userUDPBufferBytes = pool.PooledPacketBytes - 1
	defer pm.CloseAll()
	sink, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer sink.Close()
	rules := make([]protocol.RuleItem, 3)
	for i := range rules {
		rules[i] = protocol.RuleItem{ID: uint(i + 1), UserID: 7, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: sink.LocalAddr().(*net.UDPAddr).Port, Protocol: "udp"}
	}
	rules[2].UserID = 8
	for _, r := range pm.SyncRules(rules) {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	user := pm.userPolicies[7].policy
	if pm.rules[1].parent != user || pm.rules[2].parent != user || pm.rules[3].parent == user {
		t.Fatal("staged builder split/crossed user identity")
	}
	if user.UDPBufferStats().Limit != pm.userUDPBufferBytes {
		t.Fatal("configured byte limit not propagated")
	}
	for _, rule := range rules {
		c, e := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: rule.ListenPort})
		if e != nil {
			t.Fatal(e)
		}
		c.Write([]byte("budget"))
		c.Close()
		end := time.Now().Add(time.Second)
		f := pm.rules[rule.ID].udp
		for f.Stats().ResourceDrops == 0 {
			if time.Now().After(end) {
				t.Fatal("real listener ignored user byte limit", rule.ID, f.Stats())
			}
			time.Sleep(time.Millisecond)
		}
		if f.Stats().QueuedBufferBytes != 0 {
			t.Fatal("rejected packet retained bytes")
		}
	}
	if user.UDPBufferStats().Used != 0 || len(pm.CollectTrafficReports()) != 0 {
		t.Fatal("rejected payload was held or billed")
	}
	pm.SyncRules(rules)
	if pm.userPolicies[7].policy != user {
		t.Fatal("unchanged snapshot reset shared byte budget")
	}
	pm.SyncRules(nil)
	if len(pm.userPolicies) != 0 || user.UDPBufferStats().Used != 0 {
		t.Fatal("removed user retained registry entry/bytes")
	}
}

type userBudgetWriteConn struct {
	net.Conn
	writing, closed      chan struct{}
	release              <-chan struct{}
	writeOnce, closeOnce sync.Once
}

func (c *userBudgetWriteConn) Read([]byte) (int, error) { <-c.closed; return 0, io.EOF }
func (c *userBudgetWriteConn) Write(p []byte) (int, error) {
	c.writeOnce.Do(func() { close(c.writing) })
	<-c.release
	return len(p), nil
}
func (c *userBudgetWriteConn) Close() error { c.closeOnce.Do(func() { close(c.closed) }); return nil }

func TestRF03UserUDPByteBudgetReplacementWaitsForActualWrite(t *testing.T) {
	pm := NewPortManager()
	pm.userUDPBufferBytes = pool.PooledPacketBytes
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); pm.CloseAll() }()
	raw := &userBudgetWriteConn{writing: make(chan struct{}), closed: make(chan struct{}), release: release}
	item := protocol.RuleItem{ID: 1, UserID: 7, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "udp"}
	// Use the production coordinator/listener/policy chain with a controlled
	// third-party Write which ignores Close; the replacement uses the real builder.
	builder := func(item protocol.RuleItem, parent *forwarder.RulePolicy) (*RunningRule, error) {
		f, e := forwarder.NewUDPForwarderWithDialer(item.ID, item.ListenPort, "controlled:9", func(context.Context, string, string) (net.Conn, error) { return raw, nil })
		if e != nil {
			return nil, e
		}
		if e = f.SetRulePolicy(forwarder.NewRulePolicy(0, 0, 0, parent), forwarder.NewLoadBalancer("round", []string{"controlled:9"})); e != nil {
			return nil, e
		}
		l, e := f.PrepareListener(pm.listeners, nil)
		if e != nil {
			f.Close()
			return nil, e
		}
		r := newRunningRule(item)
		r.parent = parent
		r.udp = f
		r.listeners = []*forwarder.ListenerLease{l}
		return r, nil
	}
	d := newRuleReconciler(pm, context.Background(), builder)
	for _, r := range d.run(&rulePlan{ctx: context.Background(), items: []protocol.RuleItem{item}}) {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	old := pm.userPolicies[7].policy
	c, e := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: item.ListenPort})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.Write([]byte("held"))
	rf02WaitEntered(t, raw.writing)
	item.UserLimits.ConnectionLimit = 1
	sibling := item
	sibling.ID = 2
	sibling.ListenPort = policyFreePort(t)
	sibling.Protocol = "tcp"
	other := sibling
	other.ID = 3
	other.UserID = 8
	other.ListenPort = policyFreePort(t)
	done := make(chan []protocol.RuleApplyResult, 1)
	go func() { done <- pm.SyncRules([]protocol.RuleItem{item, sibling, other}) }()
	rf02WaitEntered(t, raw.closed)
	rf02WaitListener(t, other.ListenPort)
	pm.mu.RLock()
	replacement := pm.userPolicies[7].policy
	early := pm.rules[1] != nil || pm.rules[2] != nil || pm.preparing[1] != nil || pm.preparing[2] != nil
	pm.mu.RUnlock()
	if old.UDPBufferStats().Used != pool.PooledPacketBytes || replacement == old || replacement.UDPBufferStats().Used != 0 || early {
		t.Fatal("replacement bypassed live old packet", old.UDPBufferStats(), early)
	}
	unblock()
	select {
	case rows := <-done:
		for _, r := range rows {
			if r.State != "running" {
				t.Fatal(r)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replacement failed after actual write completion")
	}
	if old.UDPBufferStats().Used != 0 || replacement.UDPBufferStats().Used != 0 || pm.rules[1].parent != replacement {
		t.Fatal("refund crossed policy generations")
	}
}

func TestRF03UserUDPByteBudgetConfigAndRegistryCycles(t *testing.T) {
	pm := NewPortManager()
	if pm.userUDPBufferBytes != forwarder.DefaultUserUDPBufferBytes {
		t.Fatal("default limit")
	}
	for i := 0; i < 1000; i++ {
		uid := int64(i + 1)
		pm.mu.Lock()
		pm.prepareUserPolicies(map[int64]protocol.PolicyLimits{uid: {}})
		p := pm.userPolicies[uid].policy
		pm.prepareUserPolicies(nil)
		pm.mu.Unlock()
		if len(pm.userPolicies) != 0 || p.UDPBufferStats().Limit != forwarder.DefaultUserUDPBufferBytes || p.UDPBufferStats().Used != 0 {
			t.Fatal("historical user entry retained", i)
		}
	}
	cfg := NodeConfig{UserUDPBufferBytes: 123456, StateDir: t.TempDir()}
	a := NewAgent(cfg)
	defer a.Stop()
	if a.portMgr.userUDPBufferBytes != 123456 {
		t.Fatal("Node config not propagated")
	}
}
