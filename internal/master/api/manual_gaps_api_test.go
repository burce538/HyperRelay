package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"
	"hyperrelay/pkg/cache"

	"github.com/gin-gonic/gin"
	"github.com/wenlng/go-captcha/captcha"
)

func setupManualGapsAPIDB(t *testing.T) *model.User {
	t.Helper()
	gin.SetMode(gin.TestMode)
	prevDB := model.DB
	prevCache := cache.GlobalCache
	db, err := model.InitDB(filepath.Join(t.TempDir(), "api_gaps.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	mem := cache.NewCache(cache.Config{})
	cache.SetGlobalCacheForTest(mem)
	service.DefaultConfigService.InvalidateCache()

	t.Cleanup(func() {
		service.DefaultConfigService.InvalidateCache()
		model.DB = prevDB
		cache.SetGlobalCacheForTest(prevCache)
		pool, _ := db.DB()
		_ = pool.Close()
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	model.DB = db
	admin := &model.User{ID: 1, Username: "apiadmin", Password: "x", Admin: true, GroupID: 1}
	if err := db.Create(admin).Error; err != nil {
		t.Fatal(err)
	}
	return admin
}

func TestManualGapsAPI_RedeemSuccessHardDeleteAndExemptions(t *testing.T) {
	setupManualGapsAPIDB(t)
	ctx := context.Background()

	// Enable invite + require TG bind for first purchase (must NOT block redeem)
	if err := service.DefaultConfigService.PutKV(ctx, "invite_config", []byte(`{"enable":true,"commission_rate":"0.50","cycle":true,"force_bind_telegram":true}`)); err != nil {
		t.Fatal(err)
	}
	plan := &model.Plan{Name: "API兑换套餐", Type: "PlanType_Month", Price: "40.00", Traffic: 20 << 30, MaxRules: 15, GroupID: 1}
	if err := model.DB.Create(plan).Error; err != nil {
		t.Fatal(err)
	}
	inviter := &model.User{ID: 2, Username: "inv_redeem", Password: "x", AffBalance: "0.00", GroupID: 1}
	buyer := &model.User{ID: 3, Username: "redeem_buyer", Password: "x", Balance: "50.00", Inviter: 2, TelegramID: 0, GroupID: 1}
	_ = model.DB.Create(inviter).Error
	_ = model.DB.Create(buyer).Error

	// Code with count=1, discount=0.25 -> price = 10.00
	rc := &model.RedeemCode{Code: "ONCE-REDEEM-25", PlanID: int64(plan.ID), Count: 1, DiscountRatio: "0.25"}
	if err := model.DB.Create(rc).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.POST("/api/v1/user/shop/redeem", func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, buyer)
		HandleRedeemCode(c)
	})

	postRedeem := func() map[string]any {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/shop/redeem", bytes.NewBufferString(`{"code":"ONCE-REDEEM-25","expected_price":"10.00"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}

	res1 := postRedeem()
	if res1["code"] != float64(0) {
		t.Fatalf("expected redeem success, got %v", res1)
	}

	// Verify balance deducted (40.00), plan applied, REDEEM_ order created, 0 commission to inviter, and code hard-deleted
	var refreshedBuyer, refreshedInviter model.User
	_ = model.DB.First(&refreshedBuyer, buyer.ID).Error
	_ = model.DB.First(&refreshedInviter, inviter.ID).Error
	if refreshedBuyer.Balance != "40.00" || refreshedBuyer.PlanID != int64(plan.ID) || refreshedBuyer.MaxRules != 15 {
		t.Fatalf("unexpected buyer state after redeem: %+v", refreshedBuyer)
	}
	if refreshedInviter.AffBalance != "0.00" {
		t.Fatalf("redeem must NOT grant affiliate commission, got %s", refreshedInviter.AffBalance)
	}
	var orderCount, codeCount int64
	_ = model.DB.Model(&model.Order{}).Where("uid = ? AND order_no LIKE ?", buyer.ID, "REDEEM_%").Count(&orderCount).Error
	_ = model.DB.Unscoped().Model(&model.RedeemCode{}).Where("code = ?", "ONCE-REDEEM-25").Count(&codeCount).Error
	if orderCount != 1 || codeCount != 0 {
		t.Fatalf("expected 1 REDEEM_ order (%d) and physical hard-delete of exhausted code (%d)", orderCount, codeCount)
	}

	// Second redeem attempt must fail cleanly
	res2 := postRedeem()
	if res2["code"] == float64(0) {
		t.Fatalf("expected second redeem to fail after count=0 hard delete, got %v", res2)
	}
}

func TestManualGapsAPI_AdminOrderManualCallbackAndIdempotency(t *testing.T) {
	setupManualGapsAPIDB(t)

	u := &model.User{ID: 10, Username: "depuser", Password: "x", Balance: "5.00", GroupID: 1}
	_ = model.DB.Create(u).Error
	order := &model.Order{
		UID:           int64(u.ID),
		OrderNo:       "DEP_MANUAL_TEST_01",
		Type:          service.DepositOrderType,
		Amount:        "25.00",
		PaymentAmount: "25.00",
		Status:        service.OrderStatusOpen,
	}
	_ = model.DB.Create(order).Error

	r := gin.New()
	r.POST("/api/v1/admin/shop/order/:id/manual_callback", HandleAdminShopOrderManualCallback)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/admin/shop/order/%d/manual_callback", order.ID), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out["code"] != float64(0) {
		t.Fatalf("manual_callback failed: %v", out)
	}

	var refreshedUser model.User
	var refreshedOrder model.Order
	_ = model.DB.First(&refreshedUser, u.ID).Error
	_ = model.DB.First(&refreshedOrder, order.ID).Error
	if refreshedUser.Balance != "30.00" || refreshedOrder.Status != service.OrderStatusPaid {
		t.Fatalf("unexpected user/order after manual_callback: bal=%s status=%s", refreshedUser.Balance, refreshedOrder.Status)
	}

	// Replay manual_callback -> must NOT double-credit user balance
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req)
	_ = model.DB.First(&refreshedUser, u.ID).Error
	if refreshedUser.Balance != "30.00" {
		t.Fatalf("replay manual_callback double-credited balance to %s", refreshedUser.Balance)
	}
}

func TestManualGapsAPI_TelegramWebhookHandlerAndDerivedSecret(t *testing.T) {
	setupManualGapsAPIDB(t)
	ctx := context.Background()

	// Empty webhook_secret auto-derives a valid secret from token
	if err := service.DefaultConfigService.PutKV(ctx, "telegram-bot-config", []byte(`{"enable":true,"token":"123456:AutoSecretToken"}`)); err != nil {
		t.Fatal(err)
	}
	secret, err := service.DefaultNotifyService.GetTelegramWebhookSecret(ctx)
	if err != nil || len(secret) < 32 {
		t.Fatalf("expected auto-derived >=32 char webhook secret, got len=%d err=%v", len(secret), err)
	}

	u := &model.User{ID: 21, Username: "tgbinduser", Password: "x", GroupID: 1}
	_ = model.DB.Create(u).Error
	bindMsg, err := service.DefaultNotifyService.RequestTelegramBind(ctx, u.ID, false)
	if err != nil || !bytes.Contains([]byte(bindMsg), []byte("/bind ")) {
		t.Fatalf("RequestTelegramBind failed: %q err=%v", bindMsg, err)
	}
	idx := bytes.Index([]byte(bindMsg), []byte("/bind "))
	cmd := bindMsg[idx:]

	r := gin.New()
	r.GET("/api/v1/guest/telegram/webhook", HandleTelegramWebhook)
	r.POST("/api/v1/guest/telegram/webhook", HandleTelegramWebhook)

	// GET health check
	wGet := httptest.NewRecorder()
	r.ServeHTTP(wGet, httptest.NewRequest(http.MethodGet, "/api/v1/guest/telegram/webhook", nil))
	if wGet.Code != http.StatusOK {
		t.Fatalf("expected 200 on webhook GET, got %d", wGet.Code)
	}

	payload, _ := json.Marshal(map[string]any{
		"update_id": 1,
		"message": map[string]any{
			"from": map[string]any{"id": 998877, "is_bot": false},
			"chat": map[string]any{"id": 998877, "type": "private"},
			"text": cmd,
		},
	})

	// Bad secret -> 403
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/guest/telegram/webhook", bytes.NewReader(payload))
	reqBad.Header.Set("X-Telegram-Bot-Api-Secret-Token", "wrong-secret")
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on wrong secret, got %d", wBad.Code)
	}

	// Valid secret -> binds telegram_id=998877
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/guest/telegram/webhook", bytes.NewReader(payload))
	reqOK.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	wOK := httptest.NewRecorder()
	r.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid webhook bind, got %d %s", wOK.Code, wOK.Body.String())
	}
	var bound model.User
	_ = model.DB.First(&bound, u.ID).Error
	if bound.TelegramID != 998877 {
		t.Fatalf("expected telegram_id=998877, got %d", bound.TelegramID)
	}
}

func TestManualGapsAPI_PaymentValidationRetired410AndCaptcha15px(t *testing.T) {
	setupManualGapsAPIDB(t)

	// 1. Cyber and /api/ submit URL are rejected; valid ePay and EPUSDT are supported by SupportsCheckout()
	for _, gw := range []PaymentGateway{
		{Name: "cyber-gw", Type: "cyber", Enable: true, URL: "https://pay.example.com/submit.php", PID: "1", Secret: "s", CallbackHost: "https://panel.example.com"},
		{Name: "epusdt-gw", Type: "epusdt", Enable: true, URL: "https://pay.example.com", Secret: "s", CallbackHost: "https://panel.example.com"},
		{Name: "api-prefix", Type: "epay", Enable: true, URL: "https://pay.example.com/api/submit.php", PID: "1", Secret: "s", CallbackHost: "https://panel.example.com"},
		{Name: "valid-epay", Type: "epay", Enable: true, URL: "https://pay.example.com/submit.php", PID: "1", Secret: "s", CallbackHost: "https://panel.example.com"},
	} {
		want := gw.Name == "valid-epay" || gw.Name == "epusdt-gw"
		if got := gw.SupportsCheckout(); got != want {
			t.Fatalf("gateway %s SupportsCheckout()=%v want=%v", gw.Name, got, want)
		}
	}

	r := gin.New()
	r.POST("/retired", HandleRetiredPayment)
	r.POST("/captcha/check", HandleCheckCaptcha)

	w410 := httptest.NewRecorder()
	r.ServeHTTP(w410, httptest.NewRequest(http.MethodPost, "/retired", nil))
	if w410.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone from HandleRetiredPayment, got %d", w410.Code)
	}

	// 2. Captcha padding=15 boundary: newDx=100, newWidth=20+2*15=50 -> x<=150 passes, x=151 fails
	fixture := map[int]captcha.CharDot{
		0: {Index: 0, Dx: 100, Dy: 100, Width: 20, Height: 20},
	}
	if err := cache.GlobalCache.Set(context.Background(), "captcha:edge-fail", fixture, time.Minute); err != nil {
		t.Fatal(err)
	}
	failBody, _ := json.Marshal(map[string]string{"key": "edge-fail", "dots": "151,110"})
	reqFail := httptest.NewRequest(http.MethodPost, "/captcha/check", bytes.NewReader(failBody))
	reqFail.Header.Set("Content-Type", "application/json")
	wFail := httptest.NewRecorder()
	r.ServeHTTP(wFail, reqFail)
	var outFail map[string]any
	_ = json.Unmarshal(wFail.Body.Bytes(), &outFail)
	if outFail["code"] == float64(0) {
		t.Fatalf("expected 151 (outside padding=15 bound 150) to fail captcha check, got %v", outFail)
	}

	if err := cache.GlobalCache.Set(context.Background(), "captcha:edge-pass", fixture, time.Minute); err != nil {
		t.Fatal(err)
	}
	passBody, _ := json.Marshal(map[string]string{"key": "edge-pass", "dots": "150,110"})
	reqPass := httptest.NewRequest(http.MethodPost, "/captcha/check", bytes.NewReader(passBody))
	reqPass.Header.Set("Content-Type", "application/json")
	wPass := httptest.NewRecorder()
	r.ServeHTTP(wPass, reqPass)
	var outPass map[string]any
	_ = json.Unmarshal(wPass.Body.Bytes(), &outPass)
	if outPass["code"] != float64(0) {
		t.Fatalf("expected 14px offset (<=15px) to pass captcha check, got %v", outPass)
	}
}

func TestManualGapsAPI_TelegramBotPublicHandleRedaction(t *testing.T) {
	setupManualGapsAPIDB(t)

	if err := service.DefaultConfigService.PutKV(context.Background(), "telegram-bot-config", []byte(`{
		"enable": true,
		"token": "123456:SECRET_TOKEN_DO_NOT_LEAK",
		"webhook_secret": "supersecretwebhookvalue1234567890",
		"bot_username": "https://t.me/OurHyperRelayBot?start=1"
	}`)); err != nil {
		t.Fatalf("PutKV telegram-bot-config failed: %v", err)
	}
	if err := service.DefaultConfigService.PutKV(context.Background(), "telegram-bot-config", []byte(`{"enable":true,"bot_username":"bad user"}`)); err == nil {
		t.Fatal("expected invalid bot_username to be rejected")
	}

	r := gin.New()
	r.GET("/guest/kv/:key", HandleGuestKV)
	r.GET("/user/kv/:key", HandleUserKV)

	wGuest := httptest.NewRecorder()
	r.ServeHTTP(wGuest, httptest.NewRequest(http.MethodGet, "/guest/kv/telegram_bot", nil))
	if wGuest.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on guest /kv/telegram_bot, got %d", wGuest.Code)
	}

	wUser := httptest.NewRecorder()
	r.ServeHTTP(wUser, httptest.NewRequest(http.MethodGet, "/user/kv/telegram_bot", nil))
	if wUser.Code != http.StatusOK {
		t.Fatalf("expected 200 on user /kv/telegram_bot, got %d", wUser.Code)
	}
	body := wUser.Body.String()
	if strings.Contains(body, "SECRET_TOKEN_DO_NOT_LEAK") || strings.Contains(body, "supersecretwebhookvalue") {
		t.Fatalf("secret leaked in user /kv/telegram_bot response: %s", body)
	}
	var out struct {
		Code int    `json:"code"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(wUser.Body.Bytes(), &out); err != nil || out.Code != 0 {
		t.Fatalf("unexpected reply: %s", body)
	}
	var pub struct {
		Enable      bool   `json:"enable"`
		BotUsername string `json:"bot_username"`
	}
	if err := json.Unmarshal([]byte(out.Data), &pub); err != nil {
		t.Fatalf("invalid nested json: %q err=%v", out.Data, err)
	}
	if !pub.Enable || pub.BotUsername != "OurHyperRelayBot" {
		t.Fatalf("unexpected public bot info: %+v", pub)
	}
}
