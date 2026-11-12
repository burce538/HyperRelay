package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/cache"
)

var (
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
	ExecuteLookingGlass(ctx context.Context, uid uint, handle, method, target string) (string, error)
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

// ExecuteLookingGlass 执行网络拨测
func (s *telemetryService) ExecuteLookingGlass(ctx context.Context, uid uint, handle, method, target string) (string, error) {
	// 1. 检查站点配置是否允许 LookingGlass
	siteInfo, err := DefaultConfigService.GetSiteInfo(ctx)
	if err == nil && !siteInfo.AllowLookingGlass {
		return "", ErrLookingGlassDisabled
	}

	// 2. 单用户并发与频控
	if uid > 0 {
		if _, running := lgInFlight.LoadOrStore(uid, struct{}{}); running {
			return "", ErrLookingGlassInFlight
		}
		defer lgInFlight.Delete(uid)

		if lastTime, ok := lgCooldown.Load(uid); ok {
			if time.Since(lastTime.(time.Time)) < 3*time.Second {
				return "", ErrLookingGlassCooldown
			}
		}
		defer func() {
			lgCooldown.Store(uid, time.Now())
		}()
	}

	target = strings.TrimSpace(target)
	if !IsValidProbeTarget(target) {
		return "", ErrInvalidTarget
	}

	method = strings.ToLower(strings.TrimSpace(method))
	if method == "" {
		method = "ping"
	}

	var output string
	var executionPrefix string

	// 3. 分布式边缘节点代测
	token := ResolveNodeToken(handle)
	if token != "" {
		if node, exists := GlobalNodeManager.GetNode(token); exists && node.Online {
			res, err := GlobalNodeManager.ExecuteLookingGlass(ctx, token, method, target, 7*time.Second)
			if err == nil && res != "" {
				output = res
				executionPrefix = fmt.Sprintf("--- 节点 [%s] 真实拨测输出 ---\n", node.Name)
			}
		}
	}

	// 4. 节点未响应或主控本地测试
	if output == "" {
		pingCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()

		cmd := exec.CommandContext(pingCtx, "ping", "-c", "4", target)
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(pingCtx, "ping", "-n", "4", target)
		}

		out, err := cmd.CombinedOutput()
		output = string(out)
		if err != nil && output == "" {
			output = fmt.Sprintf("Ping 失败: %v", err)
		}
		if handle != "" {
			executionPrefix = "--- [目标节点未响应或离线，由 Master 主控节点代测输出] ---\n"
		}
	}

	return executionPrefix + output, nil
}

// GetSystemInfo 系统授权与基础特性元数据
func (s *telemetryService) GetSystemInfo(ctx context.Context) map[string]interface{} {
	allowRegister := true
	if siteInfo, err := DefaultConfigService.GetSiteInfo(ctx); err == nil {
		allowRegister = siteInfo.AllowRegister
	}

	return map[string]interface{}{
		"version":          "20261022-open",
		"name":             "HyperRelay",
		"license_expire":   4102415999, // 2099-12-31 23:59:59 脱机企业永久商业授权
		"auth_required":    true,
		"allow_register":   allowRegister,
		"enable_functions": []string{"forward", "tunnel", "shop", "probe", "quic", "terminal", "redis"},
	}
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

// ResolveNodeToken 将对外暴露的 handle (如 "node-1") 解析为节点接入 Token
func (s *telemetryService) ResolveNodeToken(ctx context.Context, handle string) (string, error) {
	if !strings.HasPrefix(handle, "node-") {
		return handle, nil
	}
	id, err := strconv.ParseUint(strings.TrimPrefix(handle, "node-"), 10, 32)
	if err != nil {
		return "", errors.New("节点不存在")
	}
	var group model.DeviceGroup
	if err := model.DB.WithContext(ctx).Select("token").First(&group, uint(id)).Error; err != nil {
		return "", errors.New("节点不存在")
	}
	return group.Token, nil
}

// SetNodeWeight 调整节点权重
func (s *telemetryService) SetNodeWeight(ctx context.Context, handle string, weight int) error {
	token, err := s.ResolveNodeToken(ctx, handle)
	if err != nil {
		return err
	}
	if weight < 0 {
		weight = 0
	} else if weight > 10 {
		weight = 10
	}
	GlobalNodeManager.SetNodeWeight(token, weight)
	return nil
}

// KickNode 断开/清理指定节点
func (s *telemetryService) KickNode(ctx context.Context, rawHandle string) error {
	token, err := s.ResolveNodeToken(ctx, rawHandle)
	if err != nil {
		return err
	}
	kicked := GlobalNodeManager.KickNode(token)

	// 若节点已离线，或前端发起了删除离线机器操作，在数据库层面将其从探针隐藏或清理
	if strings.HasPrefix(rawHandle, "node-") {
		id, err := strconv.ParseUint(strings.TrimPrefix(rawHandle, "node-"), 10, 32)
		if err == nil {
			var group model.DeviceGroup
			if model.DB.WithContext(ctx).First(&group, uint(id)).Error == nil {
				if !kicked || !GlobalNodeManager.IsNodeOnline(token) {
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

