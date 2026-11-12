package api

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanBatchAdmissionReportsRollback(t *testing.T) {
	old := model.DB
	db, err := model.InitDB(filepath.Join(t.TempDir(), "api.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { model.DB = old; p, _ := db.DB(); p.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.DeviceGroup{}, &model.ForwardRule{}, &model.ChainOutbound{}); err != nil {
		t.Fatal(err)
	}
	if err := model.InstallPlanAdmission(db); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{&model.User{ID: 1, Admin: true}, &model.DeviceGroup{ID: 10, Type: "in"}, &model.ForwardRule{ID: 1, UID: 1, DeviceGroupIn: 10, ListenPort: 19181, Paused: true, Config: `{"dest":["127.0.0.1:53"]}`}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(middleware.ContextUserKey, &model.User{ID: 1, Admin: true}) })
	r.POST("/batch", HandleBatchUpdateForwardRules)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/batch", strings.NewReader(`[{"ids":[1],"column":"paused","value":false},{"ids":[1],"column":"config","value":"bad-json"}]`)))
	var response struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Code == 0 {
		t.Fatal("failed batch reported success")
	}
	var saved model.ForwardRule
	db.First(&saved, 1)
	if !saved.Paused || saved.Config == "bad-json" {
		t.Fatal("API batch committed partial changes")
	}
}
