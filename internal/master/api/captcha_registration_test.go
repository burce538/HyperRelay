package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"
	"hyperrelay/pkg/cache"

	"github.com/gin-gonic/gin"
	"github.com/wenlng/go-captcha/captcha"
)

func TestCaptchaCheckAndInviteRegistration(t *testing.T) {
	previousDB, previousCache := model.DB, cache.GlobalCache
	db, err := model.InitDB(filepath.Join(t.TempDir(), "registration.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	memory := cache.NewCache(cache.Config{})
	cache.SetGlobalCacheForTest(memory)
	t.Cleanup(func() {
		cache.SetGlobalCacheForTest(previousCache)
		service.DefaultConfigService.InvalidateCache()
		model.DB = previousDB
		conn, _ := db.DB()
		_ = conn.Close()
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	inviter := model.User{Username: "inviter-fixture", InviteCode: "fixture-invite"}
	if err := db.Create(&inviter).Error; err != nil {
		t.Fatal(err)
	}
	policy := model.KV{Key: "site_info", Value: `{"allow_register":true,"register_policy":2,"register_captcha_policy":1}`}
	if err := db.Save(&policy).Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.POST("/captcha/check", HandleCheckCaptcha)
	router.POST("/register", HandleRegister)
	post := func(path string, body any) int {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		var reply struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		return reply.Code
	}
	seed := func(key string) {
		t.Helper()
		fixture := map[int]captcha.CharDot{
			0: {Dx: 48, Dy: 56, Width: 24, Height: 24},
			1: {Dx: 122, Dy: 141, Width: 24, Height: 24},
		}
		if err := memory.Set(context.Background(), "captcha:"+key, fixture, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	seed("wrong-order")
	if post("/captcha/check", map[string]string{"key": "wrong-order", "dots": "134,129,60,44"}) == 0 {
		t.Fatal("out-of-order fixture points accepted")
	}
	seed("known-points")
	if post("/captcha/check", map[string]string{"key": "known-points", "dots": "60,44,134,129"}) != 0 {
		t.Fatal("ordered fixture points rejected")
	}
	account := RegisterReq{Username: "registered-fixture", Password: "fixture-password", InviteCode: inviter.InviteCode, CaptchaKey: "known-points"}
	if post("/register", account) != 0 {
		t.Fatal("registration with correct captcha and invite was rejected")
	}
	var created model.User
	if err := db.Where("username = ?", account.Username).First(&created).Error; err != nil || created.Inviter != int64(inviter.ID) {
		t.Fatalf("registered user has wrong inviter: %d, %v", created.Inviter, err)
	}
	account.Username = "replayed-fixture"
	if post("/register", account) == 0 {
		t.Fatal("used verification registered another account")
	}
	if assets, runner := os.Getenv("HYPERRELAY_CAPTCHA_TEST_ASSETS"), os.Getenv("HYPERRELAY_CAPTCHA_TEST_PY"); assets != "" && runner != "" {
		verifyCaptchaInBrowser(t, seed, assets, runner, inviter)
	}
}

func verifyCaptchaInBrowser(t *testing.T, seed func(string), assets, runner string, inviter model.User) {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 300, 240))
	prompt := image.NewRGBA(image.Rect(0, 0, 120, 40))
	for _, img := range []*image.RGBA{canvas, prompt} {
		draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	}
	red := image.NewUniform(color.RGBA{R: 200, A: 255})
	blue := image.NewUniform(color.RGBA{B: 200, A: 255})
	draw.Draw(canvas, image.Rect(49, 33, 71, 55), red, image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(123, 118, 145, 140), blue, image.Point{}, draw.Src)
	draw.Draw(prompt, image.Rect(15, 9, 37, 31), red, image.Point{}, draw.Src)
	draw.Draw(prompt, image.Rect(65, 9, 87, 31), blue, image.Point{}, draw.Src)
	encode := func(img image.Image) string {
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(data.Bytes())
	}
	imageData, promptData := encode(canvas), encode(prompt)
	var challenges atomic.Uint64
	service.DefaultConfigService.InvalidateCache()
	router := gin.New()
	router.Static("/console", assets)
	router.GET("/api/v1/guest/kv/:key", HandleGuestKV)
	router.GET("/api/v1/auth/captcha/get", func(c *gin.Context) {
		key := fmt.Sprintf("browser-fixture-%d", challenges.Add(1))
		seed(key)
		c.JSON(http.StatusOK, gin.H{"code": 0, "captcha_key": key, "image_base64": imageData, "thumb_base64": promptData})
	})
	router.POST("/api/v1/auth/captcha/check", HandleCheckCaptcha)
	router.POST("/api/v1/auth/register", HandleRegister)
	router.GET("/api/v1/user/info", middleware.AuthRequired(), HandleGetUserInfo)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	output, err := exec.CommandContext(ctx, "python3", runner, server.URL, inviter.InviteCode).CombinedOutput()
	if err != nil {
		t.Fatalf("Chromium captcha registration: %v\n%s", err, output)
	}
	var created model.User
	if err := model.DB.Where("username = ?", "captcha-browser-fixture").First(&created).Error; err != nil || created.Inviter != int64(inviter.ID) {
		t.Fatalf("Chromium registration has wrong inviter: %d, %v", created.Inviter, err)
	}
	if challenges.Load() < 4 {
		t.Fatalf("Chromium requested only %d challenges", challenges.Load())
	}
	t.Log("Chromium tested reset, refresh, cancellation, failed point order and successful registration with invite")
}
