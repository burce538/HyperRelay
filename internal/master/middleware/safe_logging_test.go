package middleware

import (
	"bytes"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityLogsNeverIncludeRequestCredentials(t *testing.T) {
	var logs bytes.Buffer
	r := gin.New()
	r.Use(SafeAccessLog(&logs), SafeRecovery(&logs))
	r.GET("/client/ws", func(c *gin.Context) { panic("secret-panic-password") })
	request := httptest.NewRequest("GET", "/client/ws?token=secret-query-token", nil)
	request.Header.Set("Authorization", "secret-header-token")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	if response.Code != 500 {
		t.Fatal(response.Code)
	}
	for _, secret := range []string{"secret-panic-password", "secret-query-token", "secret-header-token"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("credential leaked in diagnostics")
		}
	}
	if !strings.Contains(logs.String(), "/client/ws") {
		t.Fatal("sanitized path lost")
	}
}
