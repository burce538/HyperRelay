package middleware

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"hyperrelay/pkg/protocol"
	"strings"
	"testing"
)

func TestConfigBodyAdmissionBeforeHandler(t *testing.T) {
	r := gin.New()
	r.Use(ConfigBodyLimit())
	called := 0
	r.POST("/api/test", func(c *gin.Context) { called++; c.Status(200) })
	for _, size := range []int{protocol.MaxControlBytes, protocol.MaxControlBytes + 1} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/test", strings.NewReader(strings.Repeat("x", size))))
		if size == protocol.MaxControlBytes && w.Code != 200 {
			t.Fatal("exact limit rejected")
		}
		if size > protocol.MaxControlBytes && w.Code != 413 {
			t.Fatal("oversized body reached handler")
		}
	}
	if called != 1 {
		t.Fatal("oversized request performed mutation")
	}
}
