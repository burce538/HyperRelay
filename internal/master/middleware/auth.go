package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const ContextUserKey = "auth_user"
const ContextSessionKey = "auth_session"
const StatusWebSocketProtocol = "hyperrelay-status"

var dummyPasswordHash, _ = bcrypt.GenerateFromPassword([]byte("unused-login-timing-hash"), bcrypt.DefaultCost)

func PadPasswordCheck(password string) {
	_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
}

// HashPassword 对密码进行加盐哈希
func HashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(bytes), err
}

// VerifyPassword keeps support for legacy plaintext credentials. A bcrypt
// credential must pass bcrypt verification even if its encoding is malformed.
func VerifyPassword(password, stored string) bool {
	if strings.HasPrefix(stored, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)) == nil
	}
	return stored != "" && subtle.ConstantTimeCompare([]byte(password), []byte(stored)) == 1
}

// GenerateToken 生成随机安全会话 Token
func GenerateToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AuthRequired 登录鉴权中间件
func AuthRequired() gin.HandlerFunc {
	return authenticate(RequestSessionToken)
}

func RequestSessionToken(c *gin.Context) string {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		return c.GetHeader("Token")
	}
	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	return authHeader
}

// Browser WebSocket clients can carry the bearer in a request subprotocol.
// The server only negotiates StatusWebSocketProtocol, never the bearer itself.
func StatusWebSocketAuth() gin.HandlerFunc {
	return WebSocketAuth(StatusWebSocketProtocol)
}

func WebSocketAuth(protocol string) gin.HandlerFunc {
	return authenticate(func(c *gin.Context) string {
		offered := strings.Split(c.GetHeader("Sec-WebSocket-Protocol"), ",")
		if len(offered) != 2 || strings.TrimSpace(offered[0]) != protocol {
			return ""
		}
		if token, ok := strings.CutPrefix(strings.TrimSpace(offered[1]), "session."); ok {
			return token
		}
		return ""
	})
}

func authenticate(readToken func(*gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := readToken(c)

		if token == "" {
			c.JSON(http.StatusOK, gin.H{"code": 401, "msg": "请先登录", "logout": true})
			c.Abort()
			return
		}

		// 3. 校验 session
		var session model.UserSession
		now := time.Now().Unix()
		if err := model.DB.WithContext(c.Request.Context()).Where("token = ? AND token_expire > ?", token, now).First(&session).Error; err != nil {
			if authStorageError(c, err) {
				return
			}
			c.JSON(http.StatusOK, gin.H{"code": 401, "msg": "会话已过期或不存在", "logout": true})
			c.Abort()
			return
		}

		// 4. 读取用户
		var user model.User
		err := model.DB.WithContext(c.Request.Context()).First(&user, session.UID).Error
		if err != nil && authStorageError(c, err) {
			return
		}
		if err != nil || user.Banned {
			c.JSON(http.StatusOK, gin.H{"code": 401, "msg": "用户不存在或已被封禁", "logout": true})
			c.Abort()
			return
		}

		c.Set(ContextUserKey, &user)
		c.Set(ContextSessionKey, session)
		c.Next()
	}
}

// A storage outage must not invalidate a valid client session. Do not log the
// query or its values: authentication queries contain bearer credentials.
func authStorageError(c *gin.Context, err error) bool {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false
	}
	logrus.WithField("category", model.DatabaseErrorKind(err)).Warn("Authentication storage query failed")
	c.Header("Retry-After", "1")
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 503, "msg": "鉴权存储暂不可用，请稍后重试"})
	return true
}

// AdminRequired 管理员权限中间件
func AdminRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		uVal, exists := c.Get(ContextUserKey)
		if !exists {
			c.JSON(http.StatusOK, gin.H{"code": 401, "msg": "未登录", "logout": true})
			c.Abort()
			return
		}
		user := uVal.(*model.User)
		if !user.Admin {
			c.JSON(http.StatusOK, gin.H{"code": 403, "msg": "需要管理员权限"})
			c.Abort()
			return
		}
		c.Next()
	}
}
