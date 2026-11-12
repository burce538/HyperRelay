package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"hyperrelay/internal/master/model"
)

func TestSubscriptionAutomaticRenewalRechecksEligibilityAndPreservesManualPause(t *testing.T) {
	db := paymentTestDB(t)
	if err := db.AutoMigrate(&model.Plan{}, &model.ForwardRule{}); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1770000000, 0)
	plan := model.Plan{Name: "2 days", Type: "PlanType_Day", Multiple: 2, Price: "2.50", Traffic: 1024}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name          string
		user          model.User
		want          bool
		expectedUntil int64
	}{
		{"expired", model.User{AutoRenew: true, Expire: now.Unix() - 1, Balance: "7.50"}, true, now.Unix() + 2*86400},
		{"quota", model.User{AutoRenew: true, Expire: now.Unix() + 600, TrafficEnable: 1024, TrafficUsed: 1024, Balance: "7.50"}, true, now.Unix() + 600 + 2*86400},
		{"healthy", model.User{AutoRenew: true, Expire: now.Unix() + 600, Balance: "7.50"}, false, now.Unix() + 600},
		{"disabled", model.User{Expire: now.Unix() - 1, Balance: "7.50"}, false, now.Unix() - 1},
		{"banned", model.User{AutoRenew: true, Banned: true, Expire: now.Unix() - 1, Balance: "7.50"}, false, now.Unix() - 1},
		{"poor", model.User{AutoRenew: true, Expire: now.Unix() - 1, Balance: "1.00"}, false, now.Unix() - 1},
	}
	for i := range cases {
		row := &cases[i]
		row.user.Username, row.user.PlanID = row.name, int64(plan.ID)
		if err := db.Create(&row.user).Error; err != nil {
			t.Fatal(err)
		}
	}
	paused := model.ForwardRule{UID: int64(cases[0].user.ID), Name: "manual pause", Paused: true}
	if err := db.Create(&paused).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		go func() {
			runAutoRenewal(db, now, func(uint) {})
			done <- struct{}{}
		}()
	}
	<-done
	<-done
	for _, row := range cases {
		var actual model.User
		var count int64
		if err := db.First(&actual, row.user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.Order{}).Where("uid = ?", row.user.ID).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if actual.Expire != row.expectedUntil {
			t.Fatalf("%s expiry = %d, want %d", row.name, actual.Expire, row.expectedUntil)
		}
		if row.want && (actual.Balance != "5.00" || actual.TrafficUsed != 0 || actual.TrafficEnable != 1024 || count != 1) {
			t.Fatalf("%s did not renew exactly once", row.name)
		}
		if !row.want && (actual.Balance != row.user.Balance || count != 0) {
			t.Fatalf("%s charged without eligibility", row.name)
		}
	}
	if err := db.First(&paused, paused.ID).Error; err != nil || !paused.Paused {
		t.Fatalf("manual pause changed, err = %v", err)
	}
}

func TestSubscriptionOrderFailureRollsBackChargeAndExpiry(t *testing.T) {
	db := paymentTestDB(t)
	if err := db.AutoMigrate(&model.Plan{}, &model.ForwardRule{}); err != nil {
		t.Fatal(err)
	}
	plan := model.Plan{Name: "month", Type: "PlanType_Month", Multiple: 2, Price: "2.50"}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "rollback", PlanID: int64(plan.ID), Balance: "7.50", Expire: 123}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER reject_subscription BEFORE INSERT ON orders BEGIN SELECT RAISE(ABORT, 'test rollback'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := applySubscription(db, user.ID, 0, false, time.Now()); err == nil {
		t.Fatal("renewal succeeded with a failed order insert")
	}
	if err := db.First(&user, user.ID).Error; err != nil || user.Balance != "7.50" || user.Expire != 123 {
		t.Fatalf("renewal modified user despite failed order insert, err = %v", err)
	}
}

func TestTelegramChallengeExpiresAndConsumesOnce(t *testing.T) {
	db := paymentTestDB(t)
	user := model.User{Username: "telegram"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1770000000, 0)
	const token = "temporary-test-token"
	challenge := func(expires int64) {
		t.Helper()
		value, err := json.Marshal(telegramBindChallenge{Digest: sha256.Sum256([]byte(token)), Expires: expires})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Save(&model.KV{Key: telegramBindKey(user.ID), Value: string(value)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	challenge(now.Unix())
	if err := consumeTelegramBinding(db, user.ID, token, 1000, now); !errors.Is(err, errTelegramBindRejected) {
		t.Fatalf("expired challenge returned %v", err)
	}
	challenge(now.Unix() + 1)
	if err := consumeTelegramBinding(db, user.ID, token, 1000, now); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&model.KV{}).Where("`key` = ?", telegramBindKey(user.ID)).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("consumed challenge remains, err = %v", err)
	}
}
