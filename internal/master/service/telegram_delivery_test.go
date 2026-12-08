package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"hyperrelay/internal/master/model"
)

func TestTelegramPersonalNotificationsAreScoped(t *testing.T) {
	db := setupTelemetryTestDB(t)
	ctx := context.Background()
	DefaultConfigService.InvalidateCache()
	t.Cleanup(DefaultConfigService.InvalidateCache)
	sent := make(chan int64, 16)
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ChatID int64 `json:"chat_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "invalid fixture message", http.StatusBadRequest)
			return
		}
		sent <- msg.ChatID
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(bot.Close)
	config, err := json.Marshal(TelegramBotConfig{Enable: true, Token: "123:fixture", APIBaseURL: bot.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := DefaultConfigService.PutKV(ctx, TelegramBotConfigKey, config); err != nil {
		t.Fatal(err)
	}
	owner := model.User{Username: "notice-owner", TelegramID: 1001}
	other := model.User{Username: "notice-other", TelegramID: 1002}
	admin := model.User{Username: "notice-admin", TelegramID: 1003, Admin: true}
	for _, account := range []*model.User{&owner, &other, &admin} {
		if err := db.Create(account).Error; err != nil {
			t.Fatal(err)
		}
	}
	group := model.DeviceGroup{UID: int64(owner.ID), Name: "own tunnel", Type: model.DGTypeOutboundByUser}
	if err := db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	list := strconv.FormatUint(uint64(group.ID), 10)
	settings := []model.UserNotificationSetting{
		{UID: int64(owner.ID), MsgType: "order_paid", Channel: 1, Mode: 1},
		{UID: int64(owner.ID), MsgType: "balance", Channel: 1, Mode: 1},
		{UID: int64(owner.ID), MsgType: "device_offline", Channel: 1, Mode: 2, List: list},
		{UID: int64(other.ID), MsgType: "order_paid", Channel: 1, Mode: 1},
		{UID: int64(other.ID), MsgType: "device_offline", Channel: 1, Mode: 2, List: list},
		{UID: int64(admin.ID), MsgType: "income", Channel: 0, Mode: 2},
	}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}
	check := func(event telegramEvent, ids ...int64) {
		t.Helper()
		deliverTelegramEvent(ctx, event)
		got := make(map[int64]int)
		for len(sent) > 0 {
			got[<-sent]++
		}
		if len(got) != len(ids) {
			t.Fatalf("deliveries for %s: %v", event.text, got)
		}
		for _, id := range ids {
			if got[id] != 1 {
				t.Fatalf("expected chat %d exactly once, got %v", id, got)
			}
		}
	}
	check(telegramEvent{kind: "income", owner: owner.ID, personalKinds: []string{"order_paid", "balance"}, text: "settled"}, owner.TelegramID, admin.TelegramID)
	check(telegramEvent{kind: "updown", group: group.ID, text: "offline"}, owner.TelegramID)
	if err := db.Model(&owner).Update("banned", true).Error; err != nil {
		t.Fatal(err)
	}
	check(telegramEvent{kind: "updown", group: group.ID, text: "back online"})
}
