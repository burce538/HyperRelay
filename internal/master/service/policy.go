package service

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

// CheckUserGroupPermission 校验用户组是否有权限使用指定设备组
func CheckUserGroupPermission(user *model.User, dgID int64, nodeType string) error {
	if dgID <= 0 || user == nil || user.Admin {
		return nil
	}
	var dg model.DeviceGroup
	if err := model.DB.First(&dg, dgID).Error; err == nil {
		return checkDeviceGroupPermission(user, dg, nodeType)
	}
	return nil
}

func checkDeviceGroupPermission(user *model.User, group model.DeviceGroup, position string) error {
	if user == nil || user.Admin || group.EnableForGID == "" {
		return nil
	}
	id := strconv.FormatInt(user.GroupID, 10)
	for _, allowed := range strings.Split(group.EnableForGID, ",") {
		if strings.TrimSpace(allowed) == id {
			return nil
		}
	}
	return fmt.Errorf("您的用户组等级 (GroupID: %d) 无权使用%s节点 [%s]", user.GroupID, position, group.Name)
}

func loadForwardDeviceGroup(db *gorm.DB, user *model.User, owner, id int64, position string) (model.DeviceGroup, error) {
	var group model.DeviceGroup
	if err := db.First(&group, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return group, fmt.Errorf("%s设备组不存在", position)
		}
		return group, err
	}
	return group, checkForwardDeviceAccess(user, owner, group, position)
}

func checkForwardDeviceAccess(user *model.User, owner int64, group model.DeviceGroup, position string) error {
	if user != nil && !user.Admin && group.IsSingleTunnel() && group.UID != owner {
		return fmt.Errorf("无权使用其他用户的单端%s节点", position)
	}
	return checkDeviceGroupPermission(user, group, position)
}

func validateForwardDeviceGroups(db *gorm.DB, user *model.User, owner, inID, outID int64) error {
	if inID <= 0 {
		return errors.New("请先选择入口设备组")
	}
	in, err := loadForwardDeviceGroup(db, user, owner, inID, "入口")
	if err != nil {
		return err
	}
	var out model.DeviceGroup
	if outID > 0 {
		out, err = loadForwardDeviceGroup(db, user, owner, outID, "出口")
		if err != nil {
			return err
		}
	}
	return checkDeviceGroupPolicy(in, out, inID, outID, false)
}

// ValidateDeviceGroupPolicy 验证入口与出口节点策略，包括：仅监控节点禁止转发、直接转发策略(direct_policy)、限制出口(allowed_out)、限制入口(allowed_in)
func ValidateDeviceGroupPolicy(user *model.User, dgInID, dgOutID int64) error {
	var inDG, outDG model.DeviceGroup
	if dgInID > 0 {
		_ = model.DB.First(&inDG, dgInID).Error
	}
	if dgOutID > 0 {
		_ = model.DB.First(&outDG, dgOutID).Error
	}
	return checkDeviceGroupPolicy(inDG, outDG, dgInID, dgOutID, false)
}

func checkDeviceGroupPolicy(inDG, outDG model.DeviceGroup, dgInID, dgOutID int64, existingRule bool) error {
	if inDG.ID != 0 {
		if inDG.IsAgentOnly() {
			return fmt.Errorf("仅监控节点 [%s] 不可作为流量转发的入口节点", inDG.Name)
		}
		config := inDG.GetParsedConfig()
		if config.DirectPolicy == 0 && dgOutID <= 0 && (!existingRule || config.DirectPolicySet) {
			return fmt.Errorf("入口节点 [%s] 禁止直接转发，必须选择出口节点", inDG.Name)
		}
		if config.DirectPolicy == 2 && dgOutID > 0 {
			return fmt.Errorf("入口节点 [%s] 已配置为强制直接转发，无需且不能指定出口节点", inDG.Name)
		}
	}
	if outDG.ID != 0 && outDG.IsAgentOnly() {
		return fmt.Errorf("仅监控节点 [%s] 不可作为流量转发的出口节点", outDG.Name)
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
