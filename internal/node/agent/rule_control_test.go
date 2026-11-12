package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"hyperrelay/pkg/protocol"
)

// Local fake Master exercises the real receive loop, not a queue-only model.
func rf02ControlFixture(t *testing.T, pm *PortManager, unblock func()) (*Agent, *websocket.Conn, <-chan protocol.RuleSyncAckPayload) {
	t.Helper()
	return planControlFixture(t, pm, unblock, false)
}
func planControlFixture(t *testing.T, pm *PortManager, unblock func(), modern bool) (*Agent, *websocket.Conn, <-chan protocol.RuleSyncAckPayload) {
	t.Helper()
	connected := make(chan *websocket.Conn, 2)
	acks := make(chan protocol.RuleSyncAckPayload, 128)
	var sockets sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		sockets.Store(conn, true)
		defer sockets.Delete(conn)
		defer conn.Close()
		var auth protocol.Message
		if conn.ReadJSON(&auth) != nil {
			return
		}
		response := protocol.AuthRespPayload{Success: true, TrafficVersion: 1}
		if modern {
			response.PlanVersion = protocol.PlanSchema
			response.PlanSession = rf06Session
			response.PlanCapabilities = protocol.PlanCapabilities()
		}
		if conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuthResp, Payload: response}) != nil {
			return
		}
		connected <- conn
		for {
			var msg struct {
				Type    protocol.MsgType            `json:"type"`
				Payload protocol.RuleSyncAckPayload `json:"payload"`
			}
			if conn.ReadJSON(&msg) != nil {
				return
			}
			if msg.Type == protocol.MsgTypeRuleSyncAck {
				acks <- msg.Payload
			}
		}
	}))
	a := NewAgent(NodeConfig{StateDir: t.TempDir(), TrustPrivateNetwork: true, MasterURL: server.URL, Token: "fixture"})
	a.portMgr.CloseAll()
	a.portMgr = pm
	done := make(chan struct{})
	go func() { a.Start(); close(done) }()
	t.Cleanup(func() {
		unblock()
		a.Stop()
		sockets.Range(func(k, v any) bool { _ = k.(*websocket.Conn).Close(); return true })
		server.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("control fixture did not stop")
		}
	})
	select {
	case conn := <-connected:
		return a, conn, acks
	case <-time.After(2 * time.Second):
		t.Fatal("control auth did not complete")
	}
	return nil, nil, nil
}

func rf02ControlSend(t *testing.T, conn *websocket.Conn, version uint64, items ...protocol.RuleItem) {
	t.Helper()
	if err := conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeRuleSync, Payload: protocol.RuleSyncPayload{Version: version, Rules: items}}); err != nil {
		t.Fatal(err)
	}
}

func rf02ControlReceipt(t *testing.T, a *Agent, conn *websocket.Conn) {
	t.Helper()
	if err := a.traffic.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: 8}}); err != nil {
		t.Fatal(err)
	}
	pending := a.traffic.pending()
	if pending == nil {
		t.Fatal("missing journal probe")
	}
	if err := conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeTrafficAck, Payload: protocol.TrafficAckPayload{Stream: pending.Stream, Sequence: pending.Sequence}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if a.traffic.pending() == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("rule close blocked control receive and durable traffic acknowledgement")
}

func TestRF02ControlRetirementDoesNotBlockTrafficACK(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	a, conn, _ := rf02ControlFixture(t, pm, unblock)
	item.Paused = true
	rf02ControlSend(t, conn, 1, item)
	rf02WaitEntered(t, entered)
	rf02ControlReceipt(t, a, conn)
}

func rf02ControlWaitACK(t *testing.T, acks <-chan protocol.RuleSyncAckPayload, version uint64) protocol.RuleSyncAckPayload {
	t.Helper()
	select {
	case ack := <-acks:
		if ack.Version != version {
			t.Fatalf("superseded version acknowledged: got %d want %d", ack.Version, version)
		}
		return ack
	case <-time.After(2 * time.Second):
		t.Fatal("latest version did not complete")
	}
	return protocol.RuleSyncAckPayload{}
}

func TestRF02ControlCoalescingPreservesPauseBarrier(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	second := first
	second.ID, second.ListenPort = 2, policyFreePort(t)
	pm.SyncRules([]protocol.RuleItem{first, second})
	var retired atomic.Int32
	pm.rules[second.ID].outboundClose = func() error { retired.Add(1); return nil }
	before := pm.rules[second.ID].instance
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first, second)
	rf02WaitEntered(t, entered)
	paused := second
	paused.Paused = true
	rf02ControlSend(t, conn, 2, first, paused)
	rf02ControlSend(t, conn, 3, first, second)
	rf02ControlReceipt(t, a, conn)
	unblock()
	rf02ControlWaitACK(t, acks, 3)
	pm.mu.RLock()
	after := pm.rules[second.ID]
	pm.mu.RUnlock()
	if retired.Load() != 1 || after == nil || after.instance == before {
		t.Fatal("coalesced pause silently preserved the old runtime")
	}
}

func TestRF02ControlMailboxBoundedAndVersionsMonotonic(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	item.Paused = true
	rf02ControlSend(t, conn, 1, item)
	rf02WaitEntered(t, entered)
	for version := uint64(2); version <= 65; version++ {
		rf02ControlSend(t, conn, version, item)
	}
	stale := item
	stale.Paused = false
	rf02ControlSend(t, conn, 64, stale)
	rf02ControlSend(t, conn, 0, stale)
	rf02ControlReceipt(t, a, conn)
	c := a.ruleControl
	c.mu.Lock()
	// The coordinator may already have consumed the latest mailbox while an
	// older retirement is still pending. In either location, 65 stays newest.
	var newest uint64
	if c.current != nil {
		newest = c.current.version
	}
	if c.pending != nil && c.pending.version > newest {
		newest = c.pending.version
	}
	valid := c.current != nil && newest == 65 && len(c.forced) <= 1
	c.mu.Unlock()
	if !valid {
		t.Fatal("mailbox grew or older/zero version replaced newer desired state")
	}
	unblock()
	rf02ControlWaitACK(t, acks, 65)
	pm.mu.RLock()
	paused := pm.rules[item.ID].item.Paused
	pm.mu.RUnlock()
	if !paused {
		t.Fatal("old plan restored a paused listener")
	}
}

func TestRF02ControlCanceledSessionDoesNotApplyPendingPlan(t *testing.T) {
	pm, item, entered, unblock := rf02BlockedRule(t)
	a, conn, _ := rf02ControlFixture(t, pm, unblock)
	paused := item
	paused.Paused = true
	rf02ControlSend(t, conn, 1, paused)
	rf02WaitEntered(t, entered)
	rf02ControlSend(t, conn, 2, item)
	rf02ControlReceipt(t, a, conn)
	_ = conn.Close()
	deadline := time.Now().Add(time.Second)
	c := a.ruleControl
	for {
		c.mu.Lock()
		canceled := c.current != nil && c.current.ctx.Err() != nil
		c.mu.Unlock()
		if canceled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("old control session did not cancel")
		}
		time.Sleep(5 * time.Millisecond)
	}
	unblock()
	deadline = time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		idle := c.current == nil && c.pending == nil
		c.mu.Unlock()
		if idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("canceled pending work was retained")
		}
		time.Sleep(5 * time.Millisecond)
	}
	pm.mu.RLock()
	runtime := pm.rules[item.ID]
	stillPaused := runtime == nil || runtime.item.Paused
	pm.mu.RUnlock()
	if !stillPaused {
		t.Fatal("disconnected session applied its queued resume")
	}
}

func TestRF02ControlInvalidLatestDoesNotEraseEarlierPause(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	second := first
	second.ID, second.ListenPort = 2, policyFreePort(t)
	pm.SyncRules([]protocol.RuleItem{first, second})
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first, second)
	rf02WaitEntered(t, entered)
	paused := second
	paused.Paused = true
	rf02ControlSend(t, conn, 2, first, paused)
	rf02ControlSend(t, conn, 3, first, second, second)
	rf02ControlReceipt(t, a, conn)
	unblock()
	ack := rf02ControlWaitACK(t, acks, 3)
	for _, r := range ack.Results {
		if r.State != "failed" {
			t.Fatal("invalid latest snapshot reported running")
		}
	}
	pm.mu.RLock()
	survived := pm.rules[second.ID] != nil
	pm.mu.RUnlock()
	if survived {
		t.Fatal("invalid coalesced snapshot erased a mandatory retirement")
	}
}

func TestRF02ControlCanceledLockWaitPreservesRetirementBarrier(t *testing.T) {
	pm, item, _, unblock := rf02BlockedRule(t)
	agentCtx, stop := context.WithCancel(context.Background())
	sessionCtx, disconnect := context.WithCancel(agentCtx)
	a := &Agent{ctx: agentCtx, portMgr: pm}
	c := &ruleControl{agent: a, forced: make(map[uint]uint64), wake: make(chan struct{}, 1), done: make(chan struct{})}
	pm.applyMu.Lock()
	var once sync.Once
	unlock := func() { once.Do(pm.applyMu.Unlock) }
	t.Cleanup(func() {
		disconnect()
		stop()
		unlock()
		unblock()
		select {
		case <-c.done:
		case <-time.After(time.Second):
			t.Error("queue worker did not exit")
		}
	})
	conn := &websocket.Conn{}
	paused := item
	paused.Paused = true
	c.submit(sessionCtx, conn, protocol.RuleSyncPayload{Version: 1, Rules: []protocol.RuleItem{paused}})
	c.submit(sessionCtx, conn, protocol.RuleSyncPayload{Version: 2, Rules: []protocol.RuleItem{item}})
	go c.run()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		running := c.current != nil
		c.mu.Unlock()
		if running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not take the latest plan")
		}
		time.Sleep(time.Millisecond)
	}
	disconnect()
	unlock()
	deadline = time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		idle := c.current == nil
		barrier := c.forced[item.ID] > 0
		c.mu.Unlock()
		if idle {
			if !barrier {
				t.Fatal("unexecuted pause barrier lost on reconnect")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("canceled lock wait did not end")
		}
		time.Sleep(time.Millisecond)
	}
}
