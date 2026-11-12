package service

import (
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"
)

// CheckUserGroupPermission 校验用户组是否有权限使用指定设备组
func CheckUserGroupPermission(user *model.User, dgID int64, nodeType string) error {
	if dgID <= 0 || user == nil || user.Admin {
		return nil
	}
	var dg model.DeviceGroup
	if err := model.DB.First(&dg, dgID).Error; err == nil && dg.EnableForGID != "" {
		allowed := false
		for _, gidStr := range strings.Split(dg.EnableForGID, ",") {
			gidStr = strings.TrimSpace(gidStr)
			if gidStr == strconv.FormatInt(user.GroupID, 10) {
				allowed = true
				break
			}
			if gidStr == "0" && user.GroupID == 0 {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("您的用户组等级 (GroupID: %d) 无权使用%s节点 [%s]", user.GroupID, nodeType, dg.Name)
		}
	}
	return nil
}

// ValidateDeviceGroupPolicy 验证入口与出口节点策略，包括：仅监控节点禁止转发、直接转发策略(direct_policy)、限制出口(allowed_out)、限制入口(allowed_in)
func ValidateDeviceGroupPolicy(user *model.User, dgInID, dgOutID int64) error {
	var inDG, outDG model.DeviceGroup
	if dgInID > 0 {
		if err := model.DB.First(&inDG, dgInID).Error; err == nil {
			if inDG.IsAgentOnly() {
				return fmt.Errorf("仅监控节点 [%s] 不可作为流量转发的入口节点", inDG.Name)
			}
			// direct_policy: 0: 禁止直接转发(必须选出口), 1: 允许, 2: 强制直接转发(不能选出口)
			inCfg := inDG.GetParsedConfig()
			if inCfg.DirectPolicy == 0 && dgOutID <= 0 {
				return fmt.Errorf("入口节点 [%s] 禁止直接转发，必须选择出口节点", inDG.Name)
			}
			if inCfg.DirectPolicy == 2 && dgOutID > 0 {
				return fmt.Errorf("入口节点 [%s] 已配置为强制直接转发，无需且不能指定出口节点", inDG.Name)
			}
		}
	}

	if dgOutID > 0 {
		if err := model.DB.First(&outDG, dgOutID).Error; err == nil {
			if outDG.IsAgentOnly() {
				return fmt.Errorf("仅监控节点 [%s] 不可作为流量转发的出口节点", outDG.Name)
			}
		}
	}

	// 限制出口 (allowed_out)
	if inDG.ID > 0 && inDG.AllowedOut != "" && dgOutID > 0 {
		allowedOutStr := inDG.AllowedOut
		if strings.Contains(allowedOutStr, "禁止单端") && outDG.IsSingleTunnel() {
			return fmt.Errorf("入口节点 [%s] 已配置禁止连接单端出口节点", inDG.Name)
		}
		allowedList := strings.Split(allowedOutStr, ",")
		isAllowed := false
		hasNumericConstraints := false
		for _, item := range allowedList {
			item = strings.TrimSpace(item)
			if idVal, err := strconv.ParseInt(item, 10, 64); err == nil {
				hasNumericConstraints = true
				if idVal == dgOutID {
					isAllowed = true
					break
				}
			}
		}
		if hasNumericConstraints && !isAllowed {
			return fmt.Errorf("入口节点 [%s] 限制仅允许连接出口节点 [%s]，当前选择 [%s] 不在允许列表中", inDG.Name, inDG.AllowedOut, outDG.Name)
		}
	}

	// 限制入口 (allowed_in)
	if outDG.ID > 0 && outDG.AllowedIn != "" && dgInID > 0 {
		allowedInStr := outDG.AllowedIn
		allowedList := strings.Split(allowedInStr, ",")
		isAllowed := false
		hasNumericConstraints := false
		for _, item := range allowedList {
			item = strings.TrimSpace(item)
			if idVal, err := strconv.ParseInt(item, 10, 64); err == nil {
				hasNumericConstraints = true
				if idVal == dgInID {
					isAllowed = true
					break
				}
			}
		}
		if hasNumericConstraints && !isAllowed {
			return fmt.Errorf("出口节点 [%s] 限制仅允许入口节点 [%s] 使用，当前入口 [%s] 无权使用该出口", outDG.Name, outDG.AllowedIn, inDG.Name)
		}
	}

	return nil
}

// Derived rows are now written in the same transaction as DeviceGroup config.
// Refresh all online participants, including old hops removed from the new path.
func SyncChainOutbounds(dg *model.DeviceGroup) {
	if dg != nil {
		GlobalNodeManager.ScheduleAllRulePlans()
	}
}
