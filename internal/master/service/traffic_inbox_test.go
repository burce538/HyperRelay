package service

import (
	"gorm.io/gorm"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"path/filepath"
	"testing"
	"time"
)

const testTrafficStream = "0123456789abcdef0123456789abcdef"

func trafficTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	old := model.DB
	db, e := model.InitDB(filepath.Join(t.TempDir(), "traffic.db"), false)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { model.DB = old; sql, _ := db.DB(); sql.Close() })
	if e = db.AutoMigrate(&model.User{}, &model.ForwardRule{}, &model.DeviceGroup{}, &model.TrafficInbox{}, &model.TrafficStream{}, &model.ChainOutbound{}, &model.Statistic{}); e != nil {
		t.Fatal(e)
	}
	db.Create(&model.User{ID: 900, Username: "traffic-user"})
	db.Create(&model.DeviceGroup{ID: 900, Token: "traffic-in", Ratio: "0.25"})
	db.Create(&model.DeviceGroup{ID: 901, Token: "traffic-out", Ratio: "0.25"})
	db.Create(&model.ForwardRule{ID: 900, UID: 900, DeviceGroupIn: 900, DeviceGroupOut: 901})
	return db
}
func trafficReport(seq uint64, n uint64) protocol.RuleReportPayload {
	return protocol.RuleReportPayload{Stream: testTrafficStream, Sequence: seq, Stats: []protocol.TrafficStatItem{{RuleID: 900, Bytes: n}}}
}
func TestTrafficInboxDuplicateOutOfOrderAndRestart(t *testing.T) {
	db := trafficTestDB(t)
	for _, sequence := range []uint64{1, 3, 1, 3, 2, 2} {
		if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(sequence, 2)); e != nil {
			t.Fatal(e)
		}
		NewTrafficAggregator(time.Second).Flush()
	}
	var rule model.ForwardRule
	db.First(&rule, 900)
	var user model.User
	db.First(&user, 900)
	if rule.TrafficUsed != 6 || user.TrafficUsed != 3 {
		t.Fatal(rule.TrafficUsed, user.TrafficUsed)
	}
	var counted model.Statistic
	if err := db.Where("type = ? AND `key` = ?", "user_traffic", "900").First(&counted).Error; err != nil || counted.Number != 3 {
		t.Fatalf("daily total must match deduplicated receipts: %v, %v", counted.Number, err)
	}
	var stream model.TrafficStream
	db.First(&stream)
	var count int64
	db.Model(&model.TrafficInbox{}).Count(&count)
	if stream.Through != 3 || count != 3 {
		t.Fatal("dedupe receipts did not compact", stream, count)
	}
	// A replay after receipt compaction still cannot charge again.
	AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 999))
	NewTrafficAggregator(time.Second).Flush()
	db.First(&rule, 900)
	if rule.TrafficUsed != 6 {
		t.Fatal("compacted replay charged")
	}
}
func TestTrafficInboxQueryAndTransactionFailureRetainData(t *testing.T) {
	db := trafficTestDB(t)
	_, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 10))
	if e != nil {
		t.Fatal(e)
	}
	db.Exec("CREATE TRIGGER traffic_test_fail BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	agg := NewTrafficAggregator(time.Second)
	agg.Flush()
	var pending int64
	db.Model(&model.TrafficInbox{}).Where("applied = ?", false).Count(&pending)
	var rule model.ForwardRule
	db.First(&rule, 900)
	if pending != 1 || rule.TrafficUsed != 0 {
		t.Fatal("partial transaction escaped", pending, rule.TrafficUsed)
	}
	db.Exec("DROP TRIGGER traffic_test_fail")
	NewTrafficAggregator(time.Second).Flush()
	db.First(&rule, 900)
	if rule.TrafficUsed != 10 {
		t.Fatal("restart lost accepted batch", rule.TrafficUsed)
	}
	// Legacy memory also survives a failed metadata query.
	legacy := NewTrafficAggregator(time.Second)
	legacy.RecordTraffic(900, 900, 7)
	db.Exec("ALTER TABLE forward_rules RENAME TO saved_rules")
	legacy.Flush()
	counter, _ := legacy.ruleDeltas.Value(uint(900))
	if counter != 7 {
		t.Fatal("query failure lost legacy delta")
	}
	db.Exec("ALTER TABLE saved_rules RENAME TO forward_rules")
	legacy.Flush()
	db.First(&rule, 900)
	if rule.TrafficUsed != 17 {
		t.Fatal(rule.TrafficUsed)
	}
}
func TestTrafficInboxOwnershipRejectsAndFreezesAcceptedMetadata(t *testing.T) {
	db := trafficTestDB(t)
	ack, e := AcceptTrafficBatch(901, testTrafficStream, trafficReport(1, 50))
	if e != nil || len(ack.Rejected) != 1 || ack.Rejected[0] != 900 {
		t.Fatal("wrong node could charge rule", ack, e)
	}
	_, e = AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 10))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 11)); e == nil {
		t.Fatal("pending identity payload changed")
	}
	db.Model(&model.DeviceGroup{}).Where("id = ?", 900).Update("ratio", "99")
	NewTrafficAggregator(time.Second).Flush()
	var user model.User
	db.First(&user, 900)
	if user.TrafficUsed != 5 {
		t.Fatal("accepted price changed", user.TrafficUsed)
	}
	var rejected int64
	db.Model(&model.TrafficInbox{}).Where("rejected <> ?", "").Count(&rejected)
	if rejected != 1 {
		t.Fatal("rejected batch audit missing")
	}
	ack, e = AcceptTrafficBatch(901, testTrafficStream, trafficReport(1, 50))
	if e != nil || len(ack.Rejected) != 1 {
		t.Fatal("lost ACK retry hid persisted rejection", ack, e)
	}
}
