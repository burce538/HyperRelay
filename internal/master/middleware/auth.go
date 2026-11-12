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
	return func(c *gin.Context) {
		token := ""

		// 1. 从 Authorization 获取 (支持 Bearer <token> 或直接 <token>)
		authHeader := c.GetHeader("Authorization")
		if authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				token = parts[1]
			} else {
				token = authHeader
			}
		}

		// 2. 从自定义 Header 或 Query 获取
		if token == "" {
			token = c.GetHeader("Token")
		}
		if token == "" {
			token = c.Query("token")
		}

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
