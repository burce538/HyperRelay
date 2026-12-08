package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupMiddlewareTestDB(t *testing.T) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "mw_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, e := db.DB(); e == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	model.DB = db
}

func TestVerifyPasswordSeparatesBcryptFromLegacyPlaintext(t *testing.T) {
	const password = "  exact password  "
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, input, stored string
		want                bool
	}{
		{"exact bcrypt password", password, hash, true},
		{"trimmed password", "exact password", hash, false},
		{"bcrypt hash as password", hash, hash, false},
		{"malformed bcrypt as password", "$2a$invalid", "$2a$invalid", false},
		{"legacy plaintext", "legacy-password", "legacy-password", true},
		{"wrong legacy plaintext", "wrong", "legacy-password", false},
		{"empty credential", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := VerifyPassword(tt.input, tt.stored); got != tt.want {
				t.Fatalf("VerifyPassword returned %t, want %t", got, tt.want)
			}
		})
	}
}

func TestAuthRequired_BannedUserImmediatelyRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupMiddlewareTestDB(t)

	u := model.User{Username: "liveban", Password: "x", GroupID: 1}
	if err := model.DB.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	tok := GenerateToken()
	if err := model.DB.Create(&model.UserSession{
		UID:         int64(u.ID),
		Token:       tok,
		TokenExpire: time.Now().Add(time.Hour).Unix(),
	}).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.GET("/ping", AuthRequired(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("expected OK before ban, got %d %s", rec.Code, rec.Body.String())
	}
	var res map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["code"] != float64(0) {
		t.Fatalf("expected code=0 before ban, got %v", res)
	}

	// Ban user while session token stays unrevoked -> AuthRequired must kick immediately
	if err := model.DB.Model(&u).Update("banned", true).Error; err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["code"] != float64(401) || res["logout"] != true {
		t.Fatalf("expected 401 logout when banned mid-session, got %v", res)
	}
}

func TestAuthRateLimit_BySourceAndIPv6Prefix64(t *testing.T) {
	gin.SetMode(gin.TestMode)
	lim := NewAuthRateLimit(2, 100)
	r := gin.New()
	r.POST("/login", lim.BySource, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// Two different hosts in the same /64 share one bucket (burst=2)
	for i, ip := range []string{"[2001:db8:1:2::1]:1234", "[2001:db8:1:2::99]:5678", "[2001:db8:1:2::beef]:9999"} {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = ip
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if i < 2 && rec.Code != http.StatusOK {
			t.Fatalf("req %d expected 200, got %d", i, rec.Code)
		}
		if i == 2 {
			if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
				t.Fatalf("expected 429 + Retry-After=60 on 3rd req in /64, got %d headers=%v", rec.Code, rec.Header())
			}
		}
	}

	// Different /64 gets fresh allowance
	reqOther := httptest.NewRequest(http.MethodPost, "/login", nil)
	reqOther.RemoteAddr = "[2001:db8:1:3::1]:1111"
	recOther := httptest.NewRecorder()
	r.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusOK {
		t.Fatalf("different /64 expected 200, got %d", recOther.Code)
	}
}

func TestStatusWebSocketAuth_ExtractsBearerFromSubprotocol(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupMiddlewareTestDB(t)

	u := model.User{Username: "wsuser", Password: "x", GroupID: 1}
	_ = model.DB.Create(&u).Error
	tok := GenerateToken()
	_ = model.DB.Create(&model.UserSession{UID: int64(u.ID), Token: tok, TokenExpire: time.Now().Add(time.Hour).Unix()}).Error

	r := gin.New()
	r.GET("/ws", StatusWebSocketAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	req.Header.Set("Sec-WebSocket-Protocol", StatusWebSocketProtocol+", session."+tok)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var res map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["code"] != float64(0) {
		t.Fatalf("expected WS subprotocol auth success, got %v", res)
	}

	reqBad := httptest.NewRequest(http.MethodGet, "/ws", nil)
	reqBad.Header.Set("Sec-WebSocket-Protocol", "wrong, session."+tok)
	recBad := httptest.NewRecorder()
	r.ServeHTTP(recBad, reqBad)
	_ = json.Unmarshal(recBad.Body.Bytes(), &res)
	if res["code"] != float64(401) {
		t.Fatalf("expected 401 on wrong WS subprotocol, got %v", res)
	}
}
