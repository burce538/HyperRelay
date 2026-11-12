package service

import (
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
	"testing"
	"time"
)

func TestPlanBackgroundQueueBoundedAndReleasesIndexes(t *testing.T) {
	trafficTestDB(t)
	m := &NodeManager{nodes: map[string]*ConnectedNode{}}
	m.pushMu.Lock()
	m.ScheduleRulePush(900)
	until := time.Now().Add(time.Second)
	for {
		m.scheduleMu.Lock()
		taken := m.scheduleRunning && len(m.scheduleQueue) == 0
		m.scheduleMu.Unlock()
		if taken {
			break
		}
		if time.Now().After(until) {
			m.pushMu.Unlock()
			t.Fatal("worker did not take first item")
		}
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 10000; i++ {
		m.ScheduleRulePush(900)
		m.ScheduleRulePush(901)
	}
	m.scheduleMu.Lock()
	bounded := len(m.scheduled) == 2 && len(m.scheduleQueue) == 2
	m.scheduleMu.Unlock()
	m.pushMu.Unlock()
	if !bounded {
		t.Fatal("burst accumulated duplicate group work")
	}
	until = time.Now().Add(3 * time.Second)
	for {
		m.scheduleMu.Lock()
		idle := !m.scheduleRunning && m.scheduleQueue == nil && m.scheduled == nil
		m.scheduleMu.Unlock()
		if idle {
			break
		}
		if time.Now().After(until) {
			t.Fatal("finished scheduler retained pending index")
		}
		time.Sleep(time.Millisecond)
	}
	// Saturate the pending ID set without starting thousands of DB operations.
	m.scheduleMu.Lock()
	m.scheduleRunning = true
	m.scheduleMu.Unlock()
	for id := uint(1); id <= maxPlanGroups+1; id++ {
		m.ScheduleRulePush(id)
	}
	m.scheduleMu.Lock()
	defer m.scheduleMu.Unlock()
	if len(m.scheduleQueue) != maxPlanGroups || len(m.scheduled) != maxPlanGroups {
		t.Fatal("group work cap exceeded")
	}
	m.scheduleQueue = nil
	m.scheduled = nil
	m.scheduleRunning = false
}

func TestPlanDeletedOrRotatedNodeIndexesPruned(t *testing.T) {
	old := &ConnectedNode{ID: 10, Token: "old", Online: true, expectedRuleIDs: map[uint]bool{1: true}}
	current := &ConnectedNode{ID: 10, Token: "new", Online: true}
	m := &NodeManager{nodes: map[string]*ConnectedNode{"old": old, "new": current}}
	m.weights.Store("old", 3)
	m.prunePlanNodes(indexPlanSnapshot(nil, []model.DeviceGroup{{ID: 10, Token: "new"}}, nil, nil))
	if len(m.nodes) != 1 || old.Online || m.nodes["new"] != current {
		t.Fatal("old node generation retained or current pruned")
	}
	if _, ok := m.weights.Load("old"); ok {
		t.Fatal("deleted token weight retained")
	}
	m.DisconnectDeviceGroup(10)
	if len(m.nodes) != 0 || current.Online {
		t.Fatal("revoked control index retained")
	}
}

func TestPlanBrokenChainCannotBecomeShortenedAuthorizedPath(t *testing.T) {
	now := time.Now()
	key := tunnel.NewIdentity().PublicKey()
	rules := []model.ForwardRule{{ID: 1, DeviceGroupIn: 10, DeviceGroupOut: 44, Config: `{"dest":["127.0.0.1:53"]}`}}
	groups := []model.DeviceGroup{{ID: 10, Type: "in", Token: "in"}, {ID: 20, Type: "out", Token: "first"}, {ID: 30, Type: "out", Token: "last"}, {ID: 44, Type: "chain", Config: `{"chain":[{"gid":20},{"gid":30}]}`}}
	// Deleted first edge leaves a surviving seq=2 row. Do not reinterpret it as
	// a one-hop chain and authorize the final target from the wrong requestor.
	input := indexPlanSnapshot(rules, groups, nil, []model.ChainOutbound{{GroupID: 44, Seq: 2, ThisHop: 30}})
	nodes := map[string]routeNode{"in": {Online: true, SecurityVersion: 1, TunnelPublicKey: key}, "first": {Online: true, SecurityVersion: 1, TunnelPublicKey: key, LastSeen: now}, "last": {Online: true, SecurityVersion: 1, TunnelPublicKey: key, LastSeen: now}}
	root, err := compileRulePlan(input, 10, nodes, now.Add(-time.Minute), now)
	if err != nil || len(root.rules) != 1 || root.rules[0].RouteError == "" {
		t.Fatal("broken chain produced a usable route", err)
	}
	last := compileTunnelPolicy(input, groups[2], nodes, now.Add(-time.Minute), now)
	if len(last.Grants) != 0 || len(last.PendingGrants) != 0 {
		t.Fatal("broken chain authorized a shortened path")
	}
	p := &compiledRulePlan{rules: []protocol.RuleItem{{ID: 1}, {ID: 1}}}
	if _, err := p.wirePayload(1, &ConnectedNode{}); err == nil {
		t.Fatal("compiler allowed colliding IDs")
	}
}
