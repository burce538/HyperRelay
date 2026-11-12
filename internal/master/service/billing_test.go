package service

import (
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"hyperrelay/internal/master/model"
	"path/filepath"
	"testing"
	"time"
)

func TestBillingExactRatiosCarryAcrossReports(t *testing.T) {
	var total uint64
	carry := ""
	for i := 0; i < 100; i++ {
		n, next, e := billableBytes(1, "0.125", "0.375", carry)
		if e != nil {
			t.Fatal(e)
		}
		total += n
		carry = next
	}
	if total != 50 || carry != "0" {
		t.Fatal(total, carry)
	}
	n, carry, e := billableBytes(9007199254740993, "1", "0", "")
	if e != nil || n != 9007199254740993 || carry != "0" {
		t.Fatal(n, carry, e)
	}
	n, carry, e = billableBytes(1, "0", "0", "1/2")
	if e != nil || n != 0 || carry != "1/2" {
		t.Fatal(n, carry, e)
	}
	n, _, e = billableBytes(3, "NaN", "Inf", "")
	if e != nil || n != 6 {
		t.Fatal("invalid ratio fallback", n, e)
	}
	if _, _, e = billableBytes(1, "1", "0", "bad"); e == nil {
		t.Fatal("corrupt remainder accepted")
	}
	if _, _, e = billableBytes(1<<63, "1", "0", ""); e == nil {
		t.Fatal("database overflow accepted")
	}
}

func TestBillingFractionAndUsageCommitTogetherAcrossRestart(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "billing.db")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	old := model.DB
	model.DB = db
	defer func() { model.DB = old; sql, _ := db.DB(); sql.Close() }()
	if e = db.AutoMigrate(&model.User{}, &model.DeviceGroup{}, &model.ForwardRule{}, &model.TrafficInbox{}, &model.TrafficStream{}, &model.Statistic{}); e != nil {
		t.Fatal(e)
	}
	user := model.User{ID: 900, Username: "billing-test"}
	if e = db.Create(&user).Error; e != nil {
		t.Fatal(e)
	}
	for _, id := range []uint{900, 901} {
		if e = db.Create(&model.DeviceGroup{ID: id, Token: string(rune(id)), Ratio: "0.25"}).Error; e != nil {
			t.Fatal(e)
		}
	}
	rule := model.ForwardRule{ID: 900, UID: 900, DeviceGroupIn: 900, DeviceGroupOut: 901}
	if e = db.Create(&rule).Error; e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		agg := NewTrafficAggregator(time.Second)
		agg.RecordTraffic(900, 900, 1)
		agg.Flush()
		db.First(&rule, 900)
		db.First(&user, 900)
		if rule.TrafficUsed != int64(i+1) || user.TrafficUsed != int64((i+1)/2) {
			t.Fatal(rule.TrafficUsed, user.TrafficUsed)
		}
		if i == 0 && rule.BillingRemainder != "1/2" {
			t.Fatal("fraction not persisted", rule.BillingRemainder)
		}
	}
	for _, id := range []uint{900, 901} {
		var group model.DeviceGroup
		db.First(&group, id)
		if group.TrafficUsed != 2 {
			t.Fatal("endpoint raw usage mismatch", id, group.TrafficUsed)
		}
	}
}
