package service

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
)

func planTestNodes() map[string]routeNode {
	return map[string]routeNode{
		"traffic-in":  {Online: true, RemoteIP: "127.0.0.1:28888", LastSeen: time.Now(), SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey()},
		"traffic-out": {Online: true, RemoteIP: "127.0.0.1:28888", LastSeen: time.Now(), SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey(), BootID: "out-boot"},
	}
}

func TestPlanSnapshotSeparatesDatabaseFromCompilation(t *testing.T) {
	db := trafficTestDB(t)
	for _, statement := range []string{
		`UPDATE device_groups SET type='in' WHERE id=900`,
		`UPDATE device_groups SET type='out' WHERE id=901`,
		`UPDATE forward_rules SET config='{"targets":["127.0.0.1:53533"],"protocol":"all"}' WHERE id=900`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	input, err := loadPlanSnapshot(db)
	if err != nil {
		t.Fatal(err)
	}
	// Mutate persisted state, then make any accidental compiler DB read fail.
	if err := db.Exec(`UPDATE users SET banned=1 WHERE id=900`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`ALTER TABLE forward_rules RENAME TO hidden_rules`).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	nodes := planTestNodes()
	root, err := compileRulePlan(input, 900, nodes, now.Add(-time.Minute), now)
	if err != nil || len(root.rules) != 1 || root.rules[0].Paused || root.rules[0].RouteError != "" {
		t.Fatalf("immutable ingress snapshot not compiled: %v, %+v", err, root.rules)
	}
	out, err := compileRulePlan(input, 901, nodes, now.Add(-time.Minute), now)
	if err != nil || len(out.tunnel.Grants) != 1 {
		t.Fatalf("immutable grants not compiled: %v", err)
	}
	if !reflect.DeepEqual(root.rules[0].Targets, out.tunnel.Grants[0].Targets) || out.tunnel.Grants[0].Peer != nodes["traffic-in"].TunnelPublicKey {
		t.Fatal("route and grant differ")
	}
	if _, err := loadPlanSnapshot(db); err == nil {
		t.Fatal("broken database yielded a new plan")
	}
}

func TestPlanSnapshotUsesOneReadTransaction(t *testing.T) {
	db := trafficTestDB(t)
	writerStarted, writerDone := make(chan struct{}), make(chan error, 1)
	triggered := false
	const hook = "rf06_writer_after_rule_read"
	if err := db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table != "forward_rules" || triggered {
			return
		}
		triggered = true
		go func() {
			close(writerStarted)
			writerDone <- db.Model(&model.User{}).Where("id = ?", 900).Update("banned", true).Error
		}()
		<-writerStarted
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Query().Remove(hook) })
	input, err := loadPlanSnapshot(db)
	if err != nil {
		t.Fatal(err)
	}
	if !triggered || input.users[900].Banned {
		t.Fatal("concurrent writer crossed snapshot read boundary")
	}
	select {
	case err := <-writerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("snapshot retained transaction after load")
	}
	var user model.User
	if err := db.First(&user, 900).Error; err != nil || !user.Banned {
		t.Fatal("writer did not commit after snapshot")
	}
}

func TestPlanReadFailureKeepsDesiredGeneration(t *testing.T) {
	for _, table := range []string{"forward_rules", "users", "device_groups", "chain_outbounds"} {
		t.Run(table, func(t *testing.T) {
			db := trafficTestDB(t)
			if err := db.Exec("ALTER TABLE " + table + " RENAME TO unavailable_table").Error; err != nil {
				t.Fatal(err)
			}
			node := &ConnectedNode{ID: 900, Token: "traffic-in", Online: true, DesiredRuleVersion: 7, AppliedRuleVersion: 7, ReportedRuleVersion: 7, expectedRuleIDs: map[uint]bool{900: true}, SendChan: make(chan []byte, 1)}
			m := &NodeManager{nodes: map[string]*ConnectedNode{node.Token: node}, ruleVersion: 7}
			m.PushRulesForDeviceGroup(900)
			if !node.rulesDirty || node.DesiredRuleVersion != 7 || node.AppliedRuleVersion != 7 || m.ruleVersion != 7 || !node.expectedRuleIDs[900] || len(node.SendChan) != 0 {
				t.Fatal("failed read replaced existing plan or published partial data")
			}
		})
	}
}

func TestPlanSnapshotCountsPausedRulesBeforeAllocation(t *testing.T) {
	db := trafficTestDB(t)
	if err := db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1000 UNION ALL SELECT x+1 FROM n WHERE x<1000+?) INSERT INTO forward_rules(id,uid,paused) SELECT x,900,1 FROM n`, maxPlanRules).Error; err != nil {
		t.Fatal(err)
	}
	var materialized bool
	const hook = "rf06_no_overbudget_materialization"
	db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "forward_rules" && len(tx.Statement.Selects) > 0 && tx.Statement.Selects[0] != "count(*)" {
			materialized = true
		}
	})
	t.Cleanup(func() { db.Callback().Query().Remove(hook) })
	input, err := loadPlanSnapshot(db)
	if !errors.Is(err, errPlanSnapshotLimit) || input != nil || materialized {
		t.Fatal("paused configuration bypassed preallocation limit", err)
	}
}

func TestPlanSnapshotTextBudgetBeforeMaterialization(t *testing.T) {
	db := trafficTestDB(t)
	// SQLite creates the oversized text, so the test does not first allocate it
	// as a Go config object. Rules and groups share the same aggregate budget.
	if err := db.Exec(`UPDATE device_groups SET config=CAST(zeroblob(?) AS TEXT) WHERE id=900`, maxPlanTextBytes).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE forward_rules SET name='超' WHERE id=900`).Error; err != nil {
		t.Fatal(err)
	}
	input, err := loadPlanSnapshot(db)
	if !errors.Is(err, errPlanSnapshotLimit) || input != nil {
		t.Fatal("text aggregation did not reject", err)
	}
}

func TestPlanExpiryAndFallbackUseCompilationClock(t *testing.T) {
	now := time.Unix(1700000000, 0)
	input := indexPlanSnapshot([]model.ForwardRule{{ID: 1, UID: 1, DeviceGroupIn: 10, DeviceGroupOut: 20, Config: `{"targets":["127.0.0.1:53"]}`}}, []model.DeviceGroup{{ID: 10, Type: "in", Token: "in"}, {ID: 20, Type: "out", Token: "out", FallbackGroup: 30}, {ID: 30, Type: "out", Token: "backup"}}, []model.User{{ID: 1, Expire: now.Unix()}}, nil)
	nodes := map[string]routeNode{"in": {Online: true, SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey()}, "out": {Online: true, LastSeen: now.Add(-time.Minute), SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey()}, "backup": {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey(), BootID: "backup"}}
	p, err := compileRulePlan(input, 10, nodes, now.Add(-time.Hour), now)
	if err != nil || !p.rules[0].Paused || p.rules[0].TunnelEpoch != "backup" {
		t.Fatal("expiry/fallback clock mismatch", err)
	}
	if grants := compileTunnelPolicy(input, input.groups[30], nodes, now.Add(-time.Hour), now).Grants; len(grants) != 0 {
		t.Fatal("expired owner still authorized")
	}
}

func TestPlanCompatibilityCannotMutateOrWeakenDesiredRules(t *testing.T) {
	p := &compiledRulePlan{rules: []protocol.RuleItem{{ID: 1, SpeedLimit: 1000, UserLimits: protocol.PolicyLimits{SpeedLimit: 100}}, {ID: 2, TunnelAddr: "127.0.0.1:28888"}, {ID: 3, RouteError: "requires capability"}}}
	original, _ := json.Marshal(p.rules)
	for _, version := range []int{0, 1} {
		data, err := p.wirePayload(9, &ConnectedNode{PolicyVersion: version, OutboundVersion: version, SecurityVersion: version})
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Payload protocol.RuleSyncPayload `json:"payload"`
		}
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		if version == 0 && (len(wire.Payload.Rules) != 1 || wire.Payload.Rules[0].SpeedLimit != 100) {
			t.Fatal("legacy output weakened compatibility guards")
		}
		if version == 1 && len(wire.Payload.Rules) != 3 {
			t.Fatal("current output dropped desired rules")
		}
	}
	after, _ := json.Marshal(p.rules)
	if string(original) != string(after) || strings.Contains(string(after), "token") {
		t.Fatal("compatibility changed compiler output")
	}
}

func TestPlanSnapshotIndexesFollowDeletionAndVersionChurn(t *testing.T) {
	db := trafficTestDB(t)
	for i := uint(1000); i < 1020; i++ {
		for _, value := range []any{&model.User{ID: i}, &model.DeviceGroup{ID: i}, &model.ForwardRule{ID: i, UID: int64(i), DeviceGroupIn: int64(i), Paused: true}, &model.ChainOutbound{GroupID: i, Seq: 1, ThisHop: int(i), NextHop: 901}} {
			if err := db.Create(value).Error; err != nil {
				t.Fatal(err)
			}
		}
		input, err := loadPlanSnapshot(db)
		if err != nil || len(input.rules) != 2 || len(input.users) != 2 || len(input.groups) != 3 || len(input.relays[i]) != 1 {
			t.Fatal("unexpected current snapshot indexes", err)
		}
		for _, value := range []any{&model.User{}, &model.DeviceGroup{}, &model.ForwardRule{}} {
			if err := db.Where("id = ?", i).Delete(value).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Where("group_id = ?", i).Delete(&model.ChainOutbound{}).Error; err != nil {
			t.Fatal(err)
		}
		next, err := loadPlanSnapshot(db)
		if err != nil || len(next.rules) != 1 || len(next.users) != 1 || len(next.groups) != 2 || len(next.relays) != 0 || len(next.chains) != 0 {
			t.Fatal("deleted indexes retained in next snapshot", err)
		}
	}
}

func TestPlanSnapshotRetainsImplicitUserOutboundType(t *testing.T) {
	db := trafficTestDB(t)
	if err := db.Model(&model.DeviceGroup{}).Where("id = ?", 901).Updates(map[string]any{"type": "", "uid": 900, "config": "{\"outbound_type\":\"direct\"}"}).Error; err != nil {
		t.Fatal(err)
	}
	input, err := loadPlanSnapshot(db)
	if err != nil {
		t.Fatal(err)
	}
	group := input.groups[901]
	if !group.IsSingleTunnel() || serverOutboundPolicy(group) == nil {
		t.Fatal("projection lost implicit user outbound identity")
	}
	if input.users[900].Username != "" || group.Ratio != "" {
		t.Fatal("snapshot included unused account metadata")
	}
}
