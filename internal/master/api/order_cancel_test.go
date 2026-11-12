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

func TestHandleUserOrderCancel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := model.DB
	db, err := model.InitDB(filepath.Join(t.TempDir(), "order_cancel.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		model.DB = previous
		pool, _ := db.DB()
		_ = pool.Close()
	})
	if err := db.AutoMigrate(&model.Order{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	model.DB = db

	user := &model.User{ID: 10, Username: "alice"}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}

	orders := []model.Order{
		{UID: 10, OrderNo: "ord-open-1", Status: "OrderStatus_Open", Amount: "10.00"},
		{UID: 10, OrderNo: "ord-closed-1", Status: "OrderStatus_Closed", Amount: "20.00"},
		{UID: 10, OrderNo: "ord-finished-1", Status: "OrderStatus_Finished", Amount: "30.00"},
		{UID: 99, OrderNo: "ord-other-user", Status: "OrderStatus_Open", Amount: "40.00"},
	}
	for _, o := range orders {
		if err := db.Create(&o).Error; err != nil {
			t.Fatal(err)
		}
	}

	r := gin.New()
	r.POST("/api/v1/user/shop/order/:order_no/cancel", func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, user)
		HandleUserOrderCancel(c)
	})

	// Case 1: Cancel open order -> Success
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/shop/order/ord-open-1/cancel", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", w.Code)
		}
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["code"].(float64) != 0 {
			t.Fatalf("expected code 0, got %v: %v", resp["code"], resp["msg"])
		}

		// Verify DB status updated
		var updated model.Order
		db.Where("order_no = ?", "ord-open-1").First(&updated)
		if updated.Status != "OrderStatus_Closed" {
			t.Fatalf("expected status OrderStatus_Closed, got %s", updated.Status)
		}
	}

	// Case 2: Cancel already closed order -> Error
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/shop/order/ord-closed-1/cancel", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["code"].(float64) == 0 {
			t.Fatalf("expected non-zero code for already closed order, got %v", resp)
		}
	}

	// Case 3: Cancel finished order -> Error
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/shop/order/ord-finished-1/cancel", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["code"].(float64) == 0 {
			t.Fatalf("expected non-zero code for finished order, got %v", resp)
		}
	}

	// Case 4: Cancel other user's order -> Error (not found)
	{
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/shop/order/ord-other-user/cancel", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["code"].(float64) == 0 {
			t.Fatalf("expected error when canceling other user's order, got %v", resp)
		}
	}
}
