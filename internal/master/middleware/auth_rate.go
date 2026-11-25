package middleware

import (
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

type AuthRateLimit struct {
	mu        sync.Mutex
	perMinute int
	global    *rate.Limiter
	entries   map[string]authRateEntry
	nextSweep time.Time
}

type authRateEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

func NewAuthRateLimit(perMinute, totalPerSecond int) *AuthRateLimit {
	return &AuthRateLimit{
		perMinute: perMinute,
		global:    rate.NewLimiter(rate.Limit(totalPerSecond), totalPerSecond*2),
		entries:   make(map[string]authRateEntry),
	}
}

func (l *AuthRateLimit) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.global.TokensAt(now) < 1 {
		return false
	}
	if !now.Before(l.nextSweep) {
		for key, entry := range l.entries {
			if now.Sub(entry.lastSeen) >= 2*time.Minute {
				delete(l.entries, key)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	entry, exists := l.entries[key]
	if !exists {
		if len(l.entries) >= 8192 {
			return false
		}
		entry.limiter = rate.NewLimiter(rate.Limit(float64(l.perMinute)/60), l.perMinute)
	}
	entry.lastSeen = now
	l.entries[key] = entry
	return entry.limiter.AllowN(now, 1) && l.global.AllowN(now, 1)
}

func (l *AuthRateLimit) BySource(c *gin.Context) {
	source := c.ClientIP()
	if ip, err := netip.ParseAddr(source); err == nil {
		ip = ip.Unmap()
		if ip.Is6() {
			source = netip.PrefixFrom(ip, 64).Masked().String()
		} else {
			source = ip.String()
		}
	}
	if l.Allow(c, source) {
		c.Next()
	}
}

func (l *AuthRateLimit) Allow(c *gin.Context, key string) bool {
	if l.allow(key, time.Now()) {
		return true
	}
	c.Header("Retry-After", "60")
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"code": 429, "msg": "操作过于频繁，请稍后再试"})
	return false
}
