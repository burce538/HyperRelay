package api

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func paymentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previous := model.DB
	db, err := model.InitDB(filepath.Join(t.TempDir(), "payment.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		model.DB = previous
		pool, _ := db.DB()
		_ = pool.Close()
	})
	if err := db.AutoMigrate(&model.Order{}, &model.User{}, &model.KV{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPaymentNotificationsAndConcurrentRetries(t *testing.T) {
	db := paymentTestDB(t)
	const secret = "isolated-test-secret"
	config, err := json.Marshal(PaymentInfo{Gateways: []PaymentGateway{{
		Name: "test", Type: "epay", Enable: true, URL: "https://checkout.example",
		CallbackHost: "https://panel.example", PID: "42", Secret: secret,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&model.KV{Key: "payment_info", Value: string(config)},
		&model.User{ID: 2, Username: "test", Balance: "1.25"},
		&model.Order{UID: 2, Type: depositOrder, Status: orderOpen, Amount: "10.00", OrderNo: "fixture",
			PaymentGateway: "test", PaymentPID: "42", PaymentAmount: "10.50"},
	} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	params := url.Values{
		"money": {"10.50"}, "out_trade_no": {"fixture"}, "pid": {"42"},
		"trade_no": {"gateway-fixture"}, "trade_status": {"TRADE_SUCCESS"}, "sign_type": {"MD5"},
	}
	router := gin.New()
	router.GET("/notify", HandleEpayNotify)
	notify := func() int {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/notify?"+params.Encode(), nil))
		return w.Code
	}
	if notify() == http.StatusOK {
		t.Fatal("unsigned notification succeeded")
	}
	bad := md5.Sum([]byte("money=9.50&out_trade_no=fixture&pid=42&trade_no=gateway-fixture&trade_status=TRADE_SUCCESS" + secret))
	params.Set("money", "9.50")
	params.Set("sign", hex.EncodeToString(bad[:]))
	if notify() == http.StatusOK {
		t.Fatal("signed but mismatched amount succeeded")
	}
	params.Set("money", "10.50")
	good := md5.Sum([]byte("money=10.50&out_trade_no=fixture&pid=42&trade_no=gateway-fixture&trade_status=TRADE_SUCCESS" + secret))
	params.Set("sign", hex.EncodeToString(good[:]))
	result := make(chan int, 8)
	for i := 0; i < cap(result); i++ {
		go func() { result <- notify() }()
	}
	for i := 0; i < cap(result); i++ {
		if code := <-result; code != http.StatusOK {
			t.Errorf("notification status = %d", code)
		}
	}
	var user model.User
	var order model.Order
	if err := db.First(&user, 2).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("order_no = ?", "fixture").First(&order).Error; err != nil {
		t.Fatal(err)
	}
	if user.Balance != "11.25" || order.Status != orderFinished {
		t.Fatalf("order and balance diverged: %s %s", order.Status, user.Balance)
	}
	if err := settleDeposit(db, order.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&user, 2).Error; err != nil || user.Balance != "11.25" {
		t.Fatalf("manual retry changed balance: %s %v", user.Balance, err)
	}
}

func TestPaymentCreditFailureLeavesOrderPending(t *testing.T) {
	db := paymentTestDB(t)
	user := model.User{ID: 2, Username: "rollback", Balance: "0.00"}
	order := model.Order{UID: 2, Type: depositOrder, Status: orderOpen, Amount: "1.00", OrderNo: "rollback"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_wallet BEFORE UPDATE OF balance ON users BEGIN SELECT RAISE(ABORT, 'fixture failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := settleDeposit(db, order.ID); err == nil {
		t.Fatal("failed wallet write was accepted")
	}
	if err := db.First(&order, order.ID).Error; err != nil || order.Status != orderOpen || order.PaidTime != 0 {
		t.Fatalf("failed credit committed order status: %+v %v", order, err)
	}
}

func TestPaymentConfigVisibility(t *testing.T) {
	db := paymentTestDB(t)
	if err := db.Create(&model.KV{Key: "payment_info", Value: "fixture-secret"}).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/guest/:key", HandleGuestKV)
	r.GET("/user/:key", HandleUserKV)
	r.GET("/admin/:key", HandleGetKV)
	for route, status := range map[string]int{
		"/guest/payment_info": 404, "/user/payment_info": 404, "/guest/telegram-bot-config": 404,
		"/guest/site_info": 200, "/user/site_notice": 200, "/admin/payment_info": 200,
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
		if w.Code != status {
			t.Errorf("%s returned %d, want %d", route, w.Code, status)
		}
	}
}
