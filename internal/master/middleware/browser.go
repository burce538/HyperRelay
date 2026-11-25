package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

func SameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	u, err := url.Parse(origins[0])
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	// A local reverse proxy may terminate TLS. An explicit https Origin with
	// the same Host remains valid there; direct TLS listeners require https.
	if err == nil && r.TLS == nil && u.Scheme == "https" {
		scheme = "https"
	}
	return err == nil && u.Scheme == scheme &&
		u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" &&
		strings.EqualFold(u.Host, r.Host)
}

// BrowserPolicy permits explicit API origins only. The bundled panel is same-origin.
func BrowserPolicy(origins string) gin.HandlerFunc {
	allowed := make(map[string]bool)
	for _, raw := range strings.Split(origins, ",") {
		origin := strings.TrimSpace(raw)
		u, err := url.Parse(origin)
		if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" &&
			u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" {
			allowed[origin] = true
		}
	}
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Frame-Options", "SAMEORIGIN")
		if c.Request.TLS != nil {
			c.Header("Strict-Transport-Security", "max-age=31536000")
		}
		origin := c.GetHeader("Origin")
		if origin != "" && strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Writer.Header().Add("Vary", "Origin")
			if allowed[origin] {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Access-Control-Allow-Methods", "POST, GET, OPTIONS, PUT, DELETE")
				c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, Token")
			}
			if c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != "" {
				if !allowed[origin] {
					c.AbortWithStatus(http.StatusForbidden)
					return
				}
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
		}
		c.Next()
	}
}
