package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"github.com/gin-gonic/gin"
)

func TestHandleRedeemCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := model.DB
	db, err := model.InitDB(filepath.Join(t.TempDir(), "shop_redeem.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		model.DB = previous
		pool, _ := db.DB()
		_ = pool.Close()
	})
	if err := db.AutoMigrate(&model.Plan{}, &model.RedeemCode{}, &model.User{}, &model.Order{}, &model.ForwardRule{}); err != nil {
		t.Fatal(err)
	}
	model.DB = db

	plan := &model.Plan{
		Name:    "QA-Test-Plan",
		Price:   "50.00",
		Traffic: 100 * 1024 * 1024 * 1024,
	}
	if err := db.Create(plan).Error; err != nil {
		t.Fatal(err)
	}

	// Discount code (50% off -> actual price 25.00)
	discountCode := &model.RedeemCode{
		Code:          "DISCOUNT-50",
		PlanID:        int64(plan.ID),
		Count:         5,
		DiscountRatio: "0.50",
	}
	if err := db.Create(discountCode).Error; err != nil {
		t.Fatal(err)
	}

	userWithZeroBalance := &model.User{
		ID:       101,
		Username: "poor_user",
		Balance:  "0.00",
	}
	if err := db.Create(userWithZeroBalance).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.GET("/api/v1/user/shop/redeem", func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, userWithZeroBalance)
		HandleRedeemCode(c)
	})
	r.POST("/api/v1/user/shop/redeem", func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, userWithZeroBalance)
		HandleRedeemCode(c)
	})

	// Case 1: GET query code info
	{
		req := httptest.NewRequest(http.MethodGet, "/api/v1/user/shop/redeem?code=DISCOUNT-50", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["code"].(float64) != 0 {
			t.Fatalf("expected code 0, got %v", resp["code"])
		}
		data := resp["data"].(map[string]interface{})
		if data["price"].(string) != "25.00" {
			t.Fatalf("expected discounted price 25.00, got %v", data["price"])
		}
	}

	// Case 2: POST redeem code with insufficient balance -> should report transparent balance error!
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/shop/redeem?code=DISCOUNT-50", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["code"].(float64) != -1 {
			t.Fatalf("expected code -1, got %v", resp["code"])
		}
		msg := resp["msg"].(string)
		if msg != "余额不足以支付折后金额 (需: ￥25.00, 当前: ￥0.00)" {
			t.Fatalf("expected transparent balance error, got %q", msg)
		}
	}
}
