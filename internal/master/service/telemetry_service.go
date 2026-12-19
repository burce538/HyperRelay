package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/cache"
	"hyperrelay/pkg/forwarder"
)

var (
	ErrProbeDeviceDenied    = errors.New("请选择有权限的在线拨测节点")
	ErrLookingGlassDisabled = errors.New("站点管理员已关闭 LookingGlass 拨测功能")
	ErrLookingGlassInFlight = errors.New("正在执行拨测任务，请勿频繁提交")
	ErrLookingGlassCooldown = errors.New("拨测请求过于频繁，请稍候再试")
	ErrInvalidTarget        = errors.New("目标地址无效，仅支持输入合法 IP、域名或 localhost")
)

var (
	lgInFlight sync.Map
	lgCooldown sync.Map
)

// IsValidProbeTarget 校验拨测目标地址安全性与合法性
func IsValidProbeTarget(target string) bool {
	target = strings.TrimSpace(target)
	if target == "" || len(target) > 255 {
		return false
	}
	if strings.ContainsAny(target, "&;|`$><\n\r ") {
		return false
	}
	// 1. IP (IPv4 或 IPv6)
	if net.ParseIP(target) != nil {
		return true
	}
	// 2. 域名或 localhost
	if target == "localhost" {
		return true
	}
	for _, ch := range target {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '.') {
			return false
		}
	}
	return strings.Contains(target, ".") && !strings.HasPrefix(target, "-") && !strings.HasSuffix(target, "-") && !strings.HasPrefix(target, ".") && !strings.HasSuffix(target, ".")
}

// ResolveNodeToken 将对外暴露的 handle (如 "node-1") 解析为节点接入 Token
func ResolveNodeToken(handle string) string {
	token, err := DefaultTelemetryService.ResolveNodeToken(context.Background(), handle)
	if err != nil {
		return handle
	}
	return token
}

// TelemetryService 系统遥测与网络拨测领域服务接口 (Station 18)
type TelemetryService interface {
	ExecuteLookingGlass(ctx context.Context, user *model.User, handle, method, target string) (string, error)
	GetSystemInfo(ctx context.Context) map[string]interface{}
	GetQueueInfo(ctx context.Context) (map[string]interface{}, error)
	GetNodeRuleStatus(ctx context.Context, groupID uint) (*RuleSyncStatus, error)
	SetNodeWeight(ctx context.Context, handle string, weight int) error
	KickNode(ctx context.Context, handle string) error
	KickOfflineNodes(ctx context.Context) error
	ResolveNodeToken(ctx context.Context, handle string) (string, error)
}

type telemetryService struct{}

var DefaultTelemetryService TelemetryService = &telemetryService{}

// parseNodeHandle 解析 "node-<gid>" 或 "node-<gid>-<instanceID>" 格式
func parseNodeHandle(handle string) (uint, string, bool) {
	if !strings.HasPrefix(handle, "node-") {
		return 0, "", false
	}
	rest := strings.TrimPrefix(handle, "node-")
	if rest == "" {
		return 0, "", false
	}
	idPart := rest
	instID := ""
	if idx := strings.IndexByte(rest, '-'); idx > 0 {
		idPart = rest[:idx]
		instID = rest[idx+1:]
		if instID == "" {
			return 0, "", false
		}
	}
	id, err := strconv.ParseUint(idPart, 10, 32)
	if err != nil {
		return 0, "", false
	}
	return uint(id), instID, true
}

// ExecuteLookingGlass 执行网络拨测
func (s *telemetryService) ExecuteLookingGlass(ctx context.Context, user *model.User, handle, method, target string) (string, error) {
	siteInfo, err := DefaultConfigService.GetSiteInfo(ctx)
	if err != nil || !siteInfo.AllowLookingGlass {
		return "", ErrLookingGlassDisabled
	}
	target = strings.TrimSpace(target)
	method = strings.ToLower(strings.TrimSpace(method))
	if !IsValidProbeTarget(target) || (method != "" && method != "ping") {
		return "", ErrInvalidTarget
	}
	if ip, err := netip.ParseAddr(target); err == nil && forwarder.AlwaysDeniedDestination(ip) {
		return "", forwarder.ErrDestinationDenied
	}

	id, instID, ok := parseNodeHandle(handle)
	if !ok {
		return "", ErrProbeDeviceDenied
	}
	var group model.DeviceGroup
	if err := model.DB.WithContext(ctx).First(&group, id).Error; err != nil ||
		!canViewDevice(user, group) || (!user.Admin && group.HideStatus == 1) {
		return "", ErrProbeDeviceDenied
	}

	uid := user.ID
	if _, running := lgInFlight.LoadOrStore(uid, struct{}{}); running {
		return "", ErrLookingGlassInFlight
	}
	defer lgInFlight.Delete(uid)
	if lastTime, ok := lgCooldown.Load(uid); ok && time.Since(lastTime.(time.Time)) < 3*time.Second {
		return "", ErrLookingGlassCooldown
	}
	defer func() { lgCooldown.Store(uid, time.Now()) }()

	targetKey := group.Token
	if instID != "" {
		targetKey = group.Token + "#" + instID
	}
	output, err := GlobalNodeManager.ExecuteLookingGlass(ctx, targetKey, "ping", target, 10*time.Second)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("--- 节点 [%s] 拨测输出 ---\n%s", group.Name, output), nil
}

// BuildVersion 由发布构建通过 -ldflags "-X hyperrelay/internal/master/service.BuildVersion=vX.Y.Z" 注入
var BuildVersion = "dev"

func downloadAssetSHA256Hex(filename string) string {
	htmlPath := strings.TrimSpace(config.GlobalConfig.HTMLPath)
	if htmlPath == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(htmlPath, "download", filename))
	if err != nil || len(raw) == 0 || len(raw) > 65536 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// GetSystemInfo 系统授权与基础特性元数据
func (s *telemetryService) GetSystemInfo(ctx context.Context) map[string]interface{} {
	allowRegister := true
	if siteInfo, err := DefaultConfigService.GetSiteInfo(ctx); err == nil {
		allowRegister = siteInfo.AllowRegister
	}

	tlsEnabled := strings.TrimSpace(config.GlobalConfig.TLSCert) != ""
	signingPubSHA256 := downloadAssetSHA256Hex("release-signing.pub")
	selfSignedCASHA256 := ""
	if tlsEnabled {
		selfSignedCASHA256 = downloadAssetSHA256Hex("master-ca.crt")
	}

	info := map[string]interface{}{
		"version":            "20261022-open",
		"release_version":    BuildVersion,
		"name":               "HyperRelay",
		"license_expire":     4102415999, // 2099-12-31 23:59:59 脱机企业永久商业授权
		"auth_required":      true,
		"allow_register":     allowRegister,
		"tls_enabled":        tlsEnabled,
		"signing_pub_sha256": signingPubSHA256,
		"enable_functions":   []string{"forward", "tunnel", "shop", "probe", "quic", "terminal", "redis"},
	}
	if selfSignedCASHA256 != "" {
		info["self_signed_ca_sha256"] = selfSignedCASHA256
	}
	return info
}

// GetQueueInfo 分布式队列深度
func (s *telemetryService) GetQueueInfo(ctx context.Context) (map[string]interface{}, error) {
	if config.GlobalConfig.DisableQueue || cache.GlobalCache == nil {
		return map[string]interface{}{
			"disabled": true,
		}, nil
	}

	trafficLen, _ := cache.GlobalCache.LLen(ctx, "queue:traffic")
	forwardLen, _ := cache.GlobalCache.LLen(ctx, "queue:forward_status")

	return map[string]interface{}{
		"traffic":        trafficLen,
		"forward_status": forwardLen,
		"disabled":       false,
	}, nil
}

// GetNodeRuleStatus 获取节点转发规则同步与健康遥测状态
func (s *telemetryService) GetNodeRuleStatus(ctx context.Context, groupID uint) (*RuleSyncStatus, error) {
	status, ok := GlobalNodeManager.GetRuleSyncStatus(groupID)
	if !ok {
		return nil, errors.New("节点未连接")
	}
	status.MasterTraffic = MasterTrafficDiagnostics()
	return &status, nil
}

// ResolveNodeToken 将对外暴露的 handle (如 "node-1" 或 "node-1-<instanceID>") 解析为节点接入键 (Token 或 Token#InstanceID)
func (s *telemetryService) ResolveNodeToken(ctx context.Context, handle string) (string, error) {
	if !strings.HasPrefix(handle, "node-") {
		return handle, nil
	}
	id, instID, ok := parseNodeHandle(handle)
	if !ok {
		return "", errors.New("节点不存在")
	}
	var group model.DeviceGroup
	if err := model.DB.WithContext(ctx).Select("token").First(&group, id).Error; err != nil {
		return "", errors.New("节点不存在")
	}
	if instID != "" {
		return group.Token + "#" + instID, nil
	}
	return group.Token, nil
}

// SetNodeWeight 调整节点权重
func (s *telemetryService) SetNodeWeight(ctx context.Context, handle string, weight int) error {
	key, err := s.ResolveNodeToken(ctx, handle)
	if err != nil {
		return err
	}
	if weight < 0 {
		weight = 0
	} else if weight > 10 {
		weight = 10
	}
	GlobalNodeManager.SetNodeWeight(key, weight)
	return nil
}

// KickNode 断开/清理指定节点
func (s *telemetryService) KickNode(ctx context.Context, rawHandle string) error {
	key, err := s.ResolveNodeToken(ctx, rawHandle)
	if err != nil {
		return err
	}
	kicked := GlobalNodeManager.KickNode(key)

	// 若设备组已无在线节点，或前端发起了删除离线机器操作，在数据库层面将其从探针隐藏或清理
	if id, instID, ok := parseNodeHandle(rawHandle); ok {
		var group model.DeviceGroup
		if model.DB.WithContext(ctx).First(&group, id).Error == nil {
			// 多节点场景下仅踢掉其中某台在线实例时，若组内仍有其他在线实例则不隐藏设备组
			if instID != "" && kicked && GlobalNodeManager.IsNodeOnline(group.Token) {
				return nil
			}
			if !kicked || !GlobalNodeManager.IsNodeOnline(group.Token) {
				var ruleCount int64
				model.DB.WithContext(ctx).Model(&model.ForwardRule{}).
					Where("device_group_in = ? OR device_group_out = ?", group.ID, group.ID).
					Count(&ruleCount)
				if ruleCount == 0 && (group.Type == "single" || group.UID > 0) {
					model.DB.WithContext(ctx).Delete(&group)
				} else {
					model.DB.WithContext(ctx).Model(&group).Update("hide_status", 1)
				}
			}
		}
	}
	return nil
}

// KickOfflineNodes 批量清理所有离线节点
func (s *telemetryService) KickOfflineNodes(ctx context.Context) error {
	GlobalNodeManager.KickOfflineNodes()

	// 遍历所有未隐藏的设备组，若离线且无规则引用，从探针隐藏或清理
	var dgs []model.DeviceGroup
	if model.DB.WithContext(ctx).Where("hide_status = 0").Find(&dgs).Error == nil {
		for _, dg := range dgs {
			if !GlobalNodeManager.IsNodeOnline(dg.Token) {
				var ruleCount int64
				model.DB.WithContext(ctx).Model(&model.ForwardRule{}).
					Where("device_group_in = ? OR device_group_out = ?", dg.ID, dg.ID).
					Count(&ruleCount)
				if ruleCount == 0 && (dg.Type == "single" || dg.UID > 0) {
					model.DB.WithContext(ctx).Delete(&dg)
				} else {
					model.DB.WithContext(ctx).Model(&dg).Update("hide_status", 1)
				}
			}
		}
	}
	return nil
}
