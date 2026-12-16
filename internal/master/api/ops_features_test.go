package api_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/router"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

func setupOpsFeatureTestEnv(t *testing.T) (*gin.Engine, string, string, uint, uint) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dbFile := filepath.Join(t.TempDir(), "ops_test.db")
	db, err := model.InitDB("sqlite3://"+dbFile, false)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	service.DefaultConfigService.InvalidateCache()
	if err := model.BootstrapDefaultData(db, "AdminPass123!"); err != nil {
		t.Fatalf("BootstrapDefaultData: %v", err)
	}

	var admin model.User
	if err := db.Where("admin = ?", true).First(&admin).Error; err != nil {
		t.Fatalf("find admin: %v", err)
	}

	hash, err := middleware.HashPassword("UserPass123!")
	if err != nil {
		t.Fatalf("hash user password: %v", err)
	}
	user := model.User{
		Username:   "opsuser",
		Password:   hash,
		GroupID:    1,
		Balance:    "0.00",
		TelegramID: 778899,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	eng := router.SetupRouter(&config.Config{
		Listen:        "127.0.0.1:0",
		DatabasePath:  "sqlite3://" + dbFile,
		DisableQueue:  true,
		TrustedProxies: []string{"127.0.0.1"},
	})

	login := func(u, p string) string {
		body, _ := json.Marshal(map[string]string{"username": u, "password": p})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		eng.ServeHTTP(w, req)
		var resp struct {
			Code int    `json:"code"`
			Data string `json:"data"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Code != 0 || resp.Data == "" {
			t.Fatalf("login %s failed: status=%d body=%s", u, w.Code, w.Body.String())
		}
		return resp.Data
	}

	return eng, login(admin.Username, "AdminPass123!"), login(user.Username, "UserPass123!"), admin.ID, user.ID
}

func doJSONReq(t *testing.T, eng *gin.Engine, method, path, token string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	eng.ServeHTTP(w, req)
	return w
}

func TestOps_EPUSDTCreateContinueAndNotifySettlement(t *testing.T) {
	eng, adminTok, userTok, _, userID := setupOpsFeatureTestEnv(t)

	const secret = "epusdt-api-token-test-secret"
	var createCalls int
	var lastOrderID string
	var lastAmount float64

	mockEpusdt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/order/create-transaction" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req map[string]interface{}
		dec := json.NewDecoder(r.Body)
		dec.UseNumber()
		if err := dec.Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		createCalls++
		lastOrderID, _ = req["order_id"].(string)
		amtNum, _ := req["amount"].(json.Number)
		lastAmount, _ = amtNum.Float64()

		// Verify outbound signature matches EPUSDT spec
		signParams := map[string]string{
			"order_id":     lastOrderID,
			"amount":       amtNum.String(),
			"notify_url":   req["notify_url"].(string),
			"redirect_url": req["redirect_url"].(string),
		}
		expected := service.DefaultPaymentService.EpusdtSignature(signParams, secret)
		if req["signature"] != hex.EncodeToString(expected[:]) {
			t.Errorf("EPUSDT outbound signature mismatch: got %v want %x", req["signature"], expected)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status_code": 200,
			"message":     "success",
			"data": map[string]interface{}{
				"trade_id":    "TRD_" + lastOrderID,
				"order_id":    lastOrderID,
				"payment_url": "https://epusdt.example.com/pay/checkout-counter/" + lastOrderID,
			},
		})
	}))
	defer mockEpusdt.Close()

	// Configure payment_info with EPUSDT (no PID needed!)
	w := doJSONReq(t, eng, http.MethodPut, "/api/v1/admin/kv/payment_info", adminTok, map[string]interface{}{
		"min_deposit": 10,
		"gateways": []map[string]interface{}{
			{
				"name":          "USDT-TRC20",
				"type":          "epusdt",
				"enable":        true,
				"url":           mockEpusdt.URL,
				"pid":           "",
				"secret":        secret,
				"callback_host": "https://panel.example.com",
				"fee_ratio":     0.05,
			},
		},
	})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"code":0`) {
		t.Fatalf("save payment_info failed: %d %s", w.Code, w.Body.String())
	}

	// Verify public payment_info exposes EPUSDT without secret
	wPub := doJSONReq(t, eng, http.MethodGet, "/api/v1/user/shop/payment_info", userTok, nil)
	if !strings.Contains(wPub.Body.String(), `"USDT-TRC20"`) || strings.Contains(wPub.Body.String(), secret) {
		t.Fatalf("unexpected public payment_info: %s", wPub.Body.String())
	}

	// Create deposit order (100 CNY + 5% fee = 105 CNY)
	wDep := doJSONReq(t, eng, http.MethodPost, "/api/v1/user/shop/deposit?return_to=console", userTok, map[string]interface{}{
		"gateway_name": "USDT-TRC20",
		"amount":       "100",
	})
	var depResp struct {
		Code int `json:"code"`
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wDep.Body.Bytes(), &depResp); err != nil || depResp.Code != 0 {
		t.Fatalf("create epusdt deposit failed: %s", wDep.Body.String())
	}
	if !strings.HasPrefix(depResp.Data.URL, "https://epusdt.example.com/pay/checkout-counter/") {
		t.Fatalf("unexpected payment url: %q", depResp.Data.URL)
	}
	if createCalls != 1 || lastAmount != 105 {
		t.Fatalf("expected 1 upstream call with amount=105, got calls=%d amount=%v", createCalls, lastAmount)
	}

	// Continue payment MUST return cached PaymentURL without duplicate upstream call
	wCont := doJSONReq(t, eng, http.MethodGet, "/api/v1/user/shop/get_deposit/"+lastOrderID+"?return_to=console", userTok, nil)
	if !strings.Contains(wCont.Body.String(), depResp.Data.URL) || createCalls != 1 {
		t.Fatalf("continue payment did not reuse cached url: calls=%d body=%s", createCalls, wCont.Body.String())
	}

	// Forged signature MUST be rejected
	wBad := doJSONReq(t, eng, http.MethodPost, "/api/v1/payment/epusdt/notify", "", map[string]interface{}{
		"trade_id":             "TRD_1",
		"order_id":             lastOrderID,
		"amount":               105,
		"actual_amount":        14.5,
		"token":                "TTestWallet123",
		"block_transaction_id": "0xabc",
		"status":               2,
		"signature":            "deadbeefdeadbeefdeadbeefdeadbeef",
	})
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("forged epusdt notify should fail 400, got %d %s", wBad.Code, wBad.Body.String())
	}

	// Valid signed EPUSDT callback -> 200 "ok" & balance credited 100.00 (net of fee)
	notifyMap := map[string]string{
		"trade_id":             "TRD_1",
		"order_id":             lastOrderID,
		"amount":               "105",
		"actual_amount":        "14.5",
		"token":                "TTestWallet123",
		"block_transaction_id": "0xabc123",
		"status":               "2",
	}
	validSig := service.DefaultPaymentService.EpusdtSignature(notifyMap, secret)
	payload := map[string]interface{}{
		"trade_id":             "TRD_1",
		"order_id":             lastOrderID,
		"amount":               105,
		"actual_amount":        14.5,
		"token":                "TTestWallet123",
		"block_transaction_id": "0xabc123",
		"status":               2,
		"signature":            hex.EncodeToString(validSig[:]),
	}
	wOK := doJSONReq(t, eng, http.MethodPost, "/api/v1/payment/epusdt/notify", "", payload)
	if wOK.Code != http.StatusOK || wOK.Body.String() != "ok" {
		t.Fatalf("valid epusdt notify failed: %d %q", wOK.Code, wOK.Body.String())
	}

	// Replay callback MUST be idempotent (still 100.00, not 200.00)
	_ = doJSONReq(t, eng, http.MethodPost, "/api/v1/payment/epusdt/notify", "", payload)
	var u model.User
	if err := model.DB.First(&u, userID).Error; err != nil {
		t.Fatal(err)
	}
	if u.Balance != "100.00" {
		t.Fatalf("expected user balance 100.00 after epusdt settlement + replay, got %s", u.Balance)
	}
}

func TestOps_TOTP2FALoginRecoveryAndAdminReset(t *testing.T) {
	eng, adminTok, userTok, _, userID := setupOpsFeatureTestEnv(t)

	// 1. Setup TOTP
	wSetup := doJSONReq(t, eng, http.MethodPost, "/api/v1/user/2fa/setup", userTok, nil)
	var setupResp struct {
		Code int `json:"code"`
		Data struct {
			Secret     string `json:"secret"`
			OTPAuthURI string `json:"otpauth_uri"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wSetup.Body.Bytes(), &setupResp); err != nil || setupResp.Code != 0 || setupResp.Data.Secret == "" {
		t.Fatalf("2fa setup failed: %s", wSetup.Body.String())
	}
	if !strings.HasPrefix(setupResp.Data.OTPAuthURI, "otpauth://totp/") {
		t.Fatalf("unexpected otpauth uri: %s", setupResp.Data.OTPAuthURI)
	}

	// 2. Bad code rejected on enable
	wBadEn := doJSONReq(t, eng, http.MethodPost, "/api/v1/user/2fa/enable", userTok, map[string]string{"code": "000000"})
	if strings.Contains(wBadEn.Body.String(), `"code":0`) {
		t.Fatalf("invalid TOTP code should not enable 2FA")
	}

	// 3. Valid TOTP enables 2FA and returns 8 recovery codes
	code, err := service.TOTPCode(setupResp.Data.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wEn := doJSONReq(t, eng, http.MethodPost, "/api/v1/user/2fa/enable", userTok, map[string]string{"code": code})
	var enResp struct {
		Code int `json:"code"`
		Data struct {
			RecoveryCodes []string `json:"recovery_codes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wEn.Body.Bytes(), &enResp); err != nil || enResp.Code != 0 || len(enResp.Data.RecoveryCodes) != 8 {
		t.Fatalf("2fa enable failed: %s", wEn.Body.String())
	}

	// 4. Login without TOTP -> code 4020 + totp_required=true
	wReq := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "opsuser", "password": "UserPass123!",
	})
	if !strings.Contains(wReq.Body.String(), `"code":4020`) || !strings.Contains(wReq.Body.String(), `"totp_required":true`) {
		t.Fatalf("expected totp_required challenge, got %s", wReq.Body.String())
	}

	// 5. Login with valid TOTP -> succeeds
	wLoginTOTP := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "opsuser", "password": "UserPass123!", "totp_code": code,
	})
	if !strings.Contains(wLoginTOTP.Body.String(), `"code":0`) {
		t.Fatalf("login with valid TOTP failed: %s", wLoginTOTP.Body.String())
	}

	// 6. Login with recovery code -> succeeds once, replay fails
	recCode := enResp.Data.RecoveryCodes[0]
	wRec1 := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "opsuser", "password": "UserPass123!", "totp_code": recCode,
	})
	if !strings.Contains(wRec1.Body.String(), `"code":0`) {
		t.Fatalf("login with recovery code failed: %s", wRec1.Body.String())
	}
	wRec2 := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "opsuser", "password": "UserPass123!", "totp_code": recCode,
	})
	if strings.Contains(wRec2.Body.String(), `"code":0`) {
		t.Fatalf("replayed recovery code MUST fail, got %s", wRec2.Body.String())
	}

	// 7. Admin reset 2FA -> disables 2FA and allows password-only login again
	wReset := doJSONReq(t, eng, http.MethodPost, "/api/v1/admin/user/"+jsonNumber(userID)+"/reset_2fa", adminTok, nil)
	if !strings.Contains(wReset.Body.String(), `"code":0`) {
		t.Fatalf("admin reset 2fa failed: %s", wReset.Body.String())
	}
	wPlain := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "opsuser", "password": "UserPass123!",
	})
	if !strings.Contains(wPlain.Body.String(), `"code":0`) {
		t.Fatalf("login after admin reset 2fa failed: %s", wPlain.Body.String())
	}
}

func jsonNumber(id uint) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestOps_TelegramSelfServicePasswordReset(t *testing.T) {
	eng, adminTok, userTok, _, _ := setupOpsFeatureTestEnv(t)

	var mu sync.Mutex
	var sentText string
	mockTG := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		if txt, ok := body["text"].(string); ok {
			sentText = txt
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "result": map[string]interface{}{"message_id": 1}})
	}))
	defer mockTG.Close()

	// Enable Telegram Bot pointing to mockTG
	wCfg := doJSONReq(t, eng, http.MethodPut, "/api/v1/admin/kv/telegram-bot-config", adminTok, map[string]interface{}{
		"enable":       true,
		"token":        "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
		"api_base_url": mockTG.URL,
	})
	if !strings.Contains(wCfg.Body.String(), `"code":0`) {
		t.Fatalf("configure telegram bot failed: %s", wCfg.Body.String())
	}

	// Request password reset code
	wReq := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/password/reset-request", "", map[string]string{"username": "opsuser"})
	if !strings.Contains(wReq.Body.String(), `"code":0`) {
		t.Fatalf("reset-request failed: %s", wReq.Body.String())
	}

	mu.Lock()
	txt := sentText
	mu.Unlock()
	m := regexp.MustCompile(`\b(\d{6})\b`).FindStringSubmatch(txt)
	if len(m) != 2 {
		t.Fatalf("expected 6-digit code in TG message, got %q", txt)
	}
	code := m[1]

	// Confirm reset with new password
	wConf := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/password/reset-confirm", "", map[string]string{
		"username":     "opsuser",
		"code":         code,
		"new_password": "NewStrongPass456!",
	})
	if !strings.Contains(wConf.Body.String(), `"code":0`) {
		t.Fatalf("reset-confirm failed: %s", wConf.Body.String())
	}

	// Old session token MUST be revoked (code 401 + logout:true)
	wOldSess := doJSONReq(t, eng, http.MethodGet, "/api/v1/user/info", userTok, nil)
	if !strings.Contains(wOldSess.Body.String(), `"code":401`) || !strings.Contains(wOldSess.Body.String(), `"logout":true`) {
		t.Fatalf("old session token should be revoked after reset, got %d %s", wOldSess.Code, wOldSess.Body.String())
	}

	// New password MUST log in cleanly
	wNewLogin := doJSONReq(t, eng, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"username": "opsuser", "password": "NewStrongPass456!",
	})
	if !strings.Contains(wNewLogin.Body.String(), `"code":0`) {
		t.Fatalf("login with new password failed: %s", wNewLogin.Body.String())
	}
}

func TestOps_AdminAuditLogAndRedaction(t *testing.T) {
	eng, adminTok, _, _, userID := setupOpsFeatureTestEnv(t)

	// Perform high-risk actions containing sensitive secrets
	w1 := doJSONReq(t, eng, http.MethodPost, "/api/v1/admin/shop/order/accounting", adminTok, map[string]interface{}{
		"uid": userID, "amount": "50.00", "message": "audit-check-bonus",
	})
	if !strings.Contains(w1.Body.String(), `"code":0`) {
		t.Fatalf("accounting failed: %s", w1.Body.String())
	}
	w2 := doJSONReq(t, eng, http.MethodPut, "/api/v1/admin/kv/metrics_config", adminTok, map[string]interface{}{
		"enable": true, "token": "SUPER-SECRET-METRICS-TOKEN-999",
	})
	if !strings.Contains(w2.Body.String(), `"code":0`) {
		t.Fatalf("put metrics_config failed: %s", w2.Body.String())
	}

	wLogs := doJSONReq(t, eng, http.MethodGet, "/api/v1/admin/audit_logs?page=1&size=20", adminTok, nil)
	body := wLogs.Body.String()
	if !strings.Contains(body, "audit-check-bonus") || !strings.Contains(body, "/admin/kv/:key") {
		t.Fatalf("expected audit logs for accounting & kv update, got %s", body)
	}
	if strings.Contains(body, "SUPER-SECRET-METRICS-TOKEN-999") {
		t.Fatalf("plaintext secret leaked into audit_logs: %s", body)
	}
	if !strings.Contains(body, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in audit_logs, got %s", body)
	}
}

func TestOps_AutoBackupRotationAndPrometheusMetrics(t *testing.T) {
	eng, adminTok, _, _, _ := setupOpsFeatureTestEnv(t)

	// 1. Metrics disabled by default -> 404
	wDis := doJSONReq(t, eng, http.MethodGet, "/metrics", "", nil)
	if wDis.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when metrics disabled, got %d", wDis.Code)
	}

	// 2. Enable metrics with secret token -> 401 without token, 200 with Bearer or ?token=
	const tok = "prom-scrape-secret-token-2026"
	_ = doJSONReq(t, eng, http.MethodPut, "/api/v1/admin/kv/metrics_config", adminTok, map[string]interface{}{
		"enable": true, "token": tok,
	})
	if wUnauth := doJSONReq(t, eng, http.MethodGet, "/metrics", "", nil); wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", wUnauth.Code)
	}
	if wBad := doJSONReq(t, eng, http.MethodGet, "/metrics?token=wrong", "", nil); wBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", wBad.Code)
	}
	wBearer := doJSONReq(t, eng, http.MethodGet, "/metrics", tok, nil)
	if wBearer.Code != http.StatusOK || !strings.Contains(wBearer.Body.String(), "hyperrelay_users_total 2") ||
		!strings.Contains(wBearer.Body.String(), "hyperrelay_build_info{") {
		t.Fatalf("unexpected metrics response: %d %s", wBearer.Code, wBearer.Body.String())
	}
	wQuery := doJSONReq(t, eng, http.MethodGet, "/metrics?token="+tok, "", nil)
	if wQuery.Code != http.StatusOK || !strings.Contains(wQuery.Body.String(), "hyperrelay_nodes_online ") {
		t.Fatalf("unexpected query-token metrics response: %d %s", wQuery.Code, wQuery.Body.String())
	}

	// 3. Configure Auto-Backup keep_count=2 and verify VACUUM INTO + rotation + API endpoints
	backupDir := filepath.Join(t.TempDir(), "bk")
	_ = doJSONReq(t, eng, http.MethodPut, "/api/v1/admin/kv/auto_backup_config", adminTok, map[string]interface{}{
		"enable":         true,
		"interval_hours": 1,
		"keep_count":     2,
		"backup_dir":     backupDir,
	})

	// Seed 2 older auto backup files + run 2 new ones -> only 2 auto files should survive
	_ = os.MkdirAll(backupDir, 0o700)
	for i, name := range []string{"hyperrelay-auto-20260101-010101.db", "hyperrelay-auto-20260102-010101.db"} {
		p := filepath.Join(backupDir, name)
		_ = os.WriteFile(p, []byte("old"), 0o600)
		ts := time.Now().Add(-time.Duration(48-i*10) * time.Hour)
		_ = os.Chtimes(p, ts, ts)
	}
	if _, err := service.RunDatabaseBackup(context.Background(), "auto"); err != nil {
		t.Fatalf("RunDatabaseBackup(auto) failed: %v", err)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	autoCount := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "hyperrelay-auto-") {
			autoCount++
		}
	}
	if autoCount != 2 {
		t.Fatalf("expected rotation to keep exactly 2 auto backups, got %d", autoCount)
	}

	// Trigger manual backup via API + list backups
	wNow := doJSONReq(t, eng, http.MethodPost, "/api/v1/admin/backup/now", adminTok, nil)
	if !strings.Contains(wNow.Body.String(), `"code":0`) || !strings.Contains(wNow.Body.String(), "hyperrelay-manual-") {
		t.Fatalf("manual backup API failed: %s", wNow.Body.String())
	}
	wList := doJSONReq(t, eng, http.MethodGet, "/api/v1/admin/backup/list", adminTok, nil)
	if !strings.Contains(wList.Body.String(), "hyperrelay-manual-") {
		t.Fatalf("backup list missing manual backup: %s", wList.Body.String())
	}
}
