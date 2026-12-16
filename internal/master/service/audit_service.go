package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"hyperrelay/internal/master/model"
)

type AuditLogQuery struct {
	Admin   string
	Action  string
	Keyword string
	Page    int
	Size    int
}

// RecordAuditLog 写入一条管理员高危操作审计记录
func RecordAuditLog(ctx context.Context, adminID uint, adminUsername, action, targetType, targetID, detail, ip string) {
	if model.DB == nil || adminID == 0 || action == "" {
		return
	}
	if len(detail) > 1024 {
		detail = detail[:1024] + "..."
	}
	row := model.AuditLog{
		CreatedAt:     time.Now(),
		AdminID:       adminID,
		AdminUsername: adminUsername,
		Action:        action,
		TargetType:    targetType,
		TargetID:      targetID,
		Detail:        detail,
		IP:            ip,
	}
	_ = model.DB.WithContext(ctx).Create(&row).Error
}

// ListAuditLogs 分页查询管理员审计日志
func ListAuditLogs(ctx context.Context, q AuditLogQuery) ([]model.AuditLog, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Size < 1 {
		q.Size = 20
	}
	if q.Size > 100 {
		q.Size = 100
	}

	tx := model.DB.WithContext(ctx).Model(&model.AuditLog{})
	if s := strings.TrimSpace(q.Admin); s != "" {
		tx = tx.Where("admin_username LIKE ?", "%"+s+"%")
	}
	if s := strings.TrimSpace(q.Action); s != "" {
		tx = tx.Where("action LIKE ?", "%"+s+"%")
	}
	if s := strings.TrimSpace(q.Keyword); s != "" {
		like := "%" + s + "%"
		tx = tx.Where("admin_username LIKE ? OR action LIKE ? OR target_type LIKE ? OR target_id LIKE ? OR detail LIKE ? OR ip LIKE ?",
			like, like, like, like, like, like)
	}

	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.AuditLog
	if err := tx.Order("id DESC").Offset((q.Page - 1) * q.Size).Limit(q.Size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

func isSensitiveAuditKey(k string) bool {
	lk := strings.ToLower(k)
	for _, needle := range []string{"password", "secret", "token", "totp", "key", "credential", "private"} {
		if strings.Contains(lk, needle) {
			return true
		}
	}
	return false
}

func sanitizeAuditValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, val := range x {
			if isSensitiveAuditKey(k) {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = sanitizeAuditValue(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = sanitizeAuditValue(item)
		}
		return out
	case string:
		if len(x) > 256 {
			return x[:256] + "..."
		}
		return x
	default:
		return v
	}
}

// SanitizeAuditPayload 脱敏并截断请求体 JSON 摘要，防止明文密钥落盘审计表
func SanitizeAuditPayload(raw []byte) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return ""
	}
	var parsed interface{}
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		if len(trimmed) > 200 {
			return trimmed[:200] + "..."
		}
		return trimmed
	}
	clean := sanitizeAuditValue(parsed)
	encoded, err := json.Marshal(clean)
	if err != nil {
		return ""
	}
	s := string(encoded)
	if len(s) > 800 {
		return s[:800] + "..."
	}
	return s
}
