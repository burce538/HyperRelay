package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

// SearchRuleRequest 规则搜索入参 (Station 6)
type SearchRuleRequest struct {
	GidIn      int64  `json:"gid_in"`
	GidOut     int64  `json:"gid_out"`
	Name       string `json:"name"`
	Dest       string `json:"dest"`
	ListenPort int    `json:"listen_port"`
}

// BatchCreateRequest 批量导入创建入参 (Station 6)
type BatchCreateRequest struct {
	DeviceGroupIn  int64  `json:"device_group_in"`
	DeviceGroupOut int64  `json:"device_group_out"`
	Content        string `json:"content"`
	Config         string `json:"config"`
	JsonSettings   string `json:"json_settings"`
}

// BatchUpdateItem 批量更新单项 (Station 6)
type BatchUpdateItem struct {
	IDs    []uint      `json:"ids"`
	Column string      `json:"column"`
	Value  interface{} `json:"value"`
}

// BatchChangeRequest 批量端口匹配修改入参 (Station 6)
type BatchChangeRequest struct {
	DeviceGroupIn int64  `json:"device_group_in"`
	Content       string `json:"content"`
	Config        string `json:"config"`
	JsonSettings  string `json:"json_settings"`
}

// SearchRules 跨用户/管理端多维检索规则 (Station 6)
func (s *forwardRuleService) SearchRules(ctx context.Context, user *model.User, targetUID int64, req SearchRuleRequest) ([]RuleDTO, error) {
	query := model.DB.WithContext(ctx).Model(&model.ForwardRule{})

	if targetUID > 0 {
		query = query.Where("uid = ?", targetUID)
	} else if user != nil && !user.Admin {
		query = query.Where("uid = ?", user.ID)
	}

	if req.Name != "" {
		query = query.Where("name LIKE ?", "%"+req.Name+"%")
	}
	if req.GidIn > 0 {
		query = query.Where("device_group_in = ?", req.GidIn)
	}
	if req.GidOut > 0 {
		query = query.Where("device_group_out = ?", req.GidOut)
	}
	if req.ListenPort > 0 {
		query = query.Where("listen_port = ?", req.ListenPort)
	}

	var rules []model.ForwardRule
	if err := query.Order("id DESC").Find(&rules).Error; err != nil {
		return nil, err
	}

	userMap := make(map[int64]string)
	dueOwners := make(map[int64]bool)
	var users []model.User
	if err := model.DB.WithContext(ctx).Select("id, username, expire, traffic_enable, traffic_used").Find(&users).Error; err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	for _, u := range users {
		userMap[int64(u.ID)] = fmt.Sprintf("%s (#%d)", u.Username, u.ID)
		dueOwners[int64(u.ID)] = RenewalDue(u, now)
	}

	dtoList := make([]RuleDTO, 0, len(rules))
	failed := GlobalNodeManager.FailedForwardRuleIDs()
	portRanges := ingressPortRangesForRules(ctx, rules)
	for _, r := range rules {
		if req.Dest != "" && !matchesRuleDestination(r, req.Dest) {
			continue
		}
		if _, ok := failed[r.ID]; ok || r.Status == "failed" {
			r.Status = "ForwardRuleStatus_Failed"
		}
		uName := userMap[r.UID]
		if uName == "" {
			uName = fmt.Sprintf("UID #%d", r.UID)
		}
		localPort := ResolveLocalListenPort(r.ListenPort, portRanges[r.DeviceGroupIn])
		if localPort == r.ListenPort {
			localPort = 0
		}
		dtoList = append(dtoList, RuleDTO{
			ForwardRule:      r,
			LocalListenPort:  localPort,
			QuotaBlocked:     dueOwners[r.UID],
			DisplayUsername:  uName,
			DisplayName:      fmt.Sprintf("%s (#%d)", r.Name, r.ID),
			DisplayTraffic:   fmt.Sprintf("%.2f GiB", float64(r.TrafficUsed)/(1024*1024*1024)),
			DisplayUpdatedAt: r.UpdatedAt.Format("2006-01-02 15:04:05"),
		})
	}

	return dtoList, nil
}

func matchesRuleDestination(rule model.ForwardRule, dest string) bool {
	for _, target := range rule.GetParsedConfig().Targets {
		if strings.Contains(target, dest) {
			return true
		}
	}
	return false
}

// BatchCreateRules 批量导入创建转发规则 (Station 6)
func (s *forwardRuleService) BatchCreateRules(ctx context.Context, user *model.User, targetUID int64, folderID uint, req BatchCreateRequest) (int, int, error) {
	if req.DeviceGroupIn <= 0 {
		return 0, 0, errors.New("请先选择入口设备组")
	}

	db := model.DB.WithContext(ctx)
	if err := validateForwardDeviceGroups(db, user, targetUID, req.DeviceGroupIn, req.DeviceGroupOut); err != nil {
		return 0, 0, err
	}

	var targetUser model.User
	if user != nil && int64(user.ID) == targetUID {
		targetUser = *user
	} else {
		_ = model.DB.WithContext(ctx).First(&targetUser, targetUID).Error
	}
	var currentRuleCount int64
	if targetUser.MaxRules > 0 {
		model.DB.WithContext(ctx).Model(&model.ForwardRule{}).Where("uid = ?", targetUID).Count(&currentRuleCount)
		if currentRuleCount >= targetUser.MaxRules {
			return 0, 0, fmt.Errorf("已达到最大规则数限制 (%d/%d)，无法继续导入", currentRuleCount, targetUser.MaxRules)
		}
	}

	var inDG model.DeviceGroup
	_ = model.DB.WithContext(ctx).First(&inDG, req.DeviceGroupIn).Error
	intervals := ParsePortRanges(inDG.PortRange)

	if err := CheckForwardFolder(model.DB.WithContext(ctx), targetUID, folderID); err != nil {
		return 0, 0, err
	}
	common := req.Config
	if req.JsonSettings != "" {
		common = req.JsonSettings
	}
	commonConfig, err := DecodeForwardConfig(common, 0)
	if err != nil {
		return 0, 0, err
	}

	if strings.Count(req.Content, "\n") >= 128 {
		return 0, 0, errors.New("每次导入最多128行")
	}
	lines := strings.Split(req.Content, "\n")
	rejectedCount := 0
	createdCount := 0

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		rule, err := parseBatchRule(line, commonConfig, req.DeviceGroupOut)
		if err != nil {
			rejectedCount++
			continue
		}
		if rule.DeviceGroupOut != req.DeviceGroupOut {
			if err := validateForwardDeviceGroups(db, user, targetUID, req.DeviceGroupIn, rule.DeviceGroupOut); err != nil {
				rejectedCount++
				continue
			}
		}

		ruleCfg := rule.GetParsedConfig()
		if err := validateRuleTLSInboundPolicy(inDG, ruleCfg); err != nil {
			rejectedCount++
			continue
		}

		listenPort := rule.ListenPort
		if listenPort <= 0 || !IsPortAllowed(listenPort, intervals) {
			listenPort = AllocatePort(req.DeviceGroupIn, inDG.PortRange)
		}
		if listenPort <= 0 {
			continue
		}

		if err := checkPortAndSNIConflictTx(db, inDG, 0, listenPort, ruleCfg); err != nil {
			if len(ruleCfg.TLS) > 0 {
				rejectedCount++
				continue
			}
			listenPort = AllocatePort(req.DeviceGroupIn, inDG.PortRange)
			if listenPort <= 0 {
				continue
			}
		}

		if targetUser.MaxRules > 0 && (currentRuleCount+int64(createdCount)) >= targetUser.MaxRules {
			rejectedCount++
			continue
		}

		rule.UID = targetUID
		rule.ListenPort = listenPort
		rule.DeviceGroupIn = req.DeviceGroupIn
		if err := saveAndPushForwardRule(ctx, &rule, folderID); err != nil {
			rejectedCount++
			continue
		}
		createdCount++
	}

	return createdCount, rejectedCount, nil
}

func parseBatchRule(line string, commonConfig map[string]interface{}, defaultOut int64) (model.ForwardRule, error) {
	config := forwardConfigFromMap(commonConfig)
	rule := model.ForwardRule{DeviceGroupOut: defaultOut, Status: "normal"}
	if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
		input, err := DecodeForwardConfig(line, 0)
		if err != nil {
			return model.ForwardRule{}, err
		}
		config.MergeWithMap(input)
		rule.Name, _ = input["name"].(string)
		if port, ok := input["listen_port"].(float64); ok && port > 0 {
			rule.ListenPort = int(port)
		}
		if out, ok := input["device_group_out"].(float64); ok && out > 0 {
			rule.DeviceGroupOut = int64(out)
		}
	} else {
		parts := strings.Split(line, ",")
		target := line
		if len(parts) >= 2 {
			rule.Name = strings.TrimSpace(parts[0])
			target = strings.TrimSpace(parts[1])
		}
		config.Targets = []string{target}
	}
	if err := ValidateForwardTargets(config); err != nil {
		return model.ForwardRule{}, err
	}
	if rule.Name == "" {
		if len(config.Targets) > 0 {
			rule.Name = config.Targets[0]
		} else {
			rule.Name = fmt.Sprintf("batch-%d", time.Now().UnixNano()%100000)
		}
	}
	rule.Config = config.ToJSON()
	return rule, nil
}

// BatchUpdateRules 批量更新规则属性 (Station 6)
func (s *forwardRuleService) BatchUpdateRules(ctx context.Context, user *model.User, targetUID int64, items []BatchUpdateItem) error {
	if len(items) > 128 {
		return errors.New("批量修改最多128项")
	}

	var allAffectedIDs []uint
	for _, item := range items {
		allAffectedIDs = append(allAffectedIDs, item.IDs...)
	}
	if len(allAffectedIDs) > 1024 {
		return errors.New("批量修改最多1024个规则ID")
	}

	type preparedUpdate struct {
		IDs    []uint
		Column string
		Value  interface{}
	}
	prepared := make([]preparedUpdate, 0, len(items))
	var routeIDs []uint
	changedEntrances := make(map[uint]bool)

	for _, item := range items {
		if len(item.IDs) == 0 {
			continue
		}
		var value interface{}
		switch item.Column {
		case "paused":
			b, ok := item.Value.(bool)
			if !ok {
				return errors.New("批量修改未提交: invalid paused value")
			}
			value = b
		case "device_group_in", "device_group_out":
			gid, e := strconv.ParseInt(fmt.Sprintf("%v", item.Value), 10, 64)
			if e != nil || gid < 0 {
				return errors.New("批量修改未提交: invalid device group value")
			}
			value = gid
			routeIDs = append(routeIDs, item.IDs...)
			if item.Column == "device_group_in" {
				for _, id := range item.IDs {
					changedEntrances[id] = true
				}
			}
		case "config_patch":
			patch, ok := item.Value.(map[string]interface{})
			if !ok || !validRuleTuningPatch(patch) {
				return errors.New("批量修改未提交: 无效的高级配置参数")
			}
			value = patch
		case "config":
			text, ok := item.Value.(string)
			if !ok {
				return errors.New("批量修改未提交: invalid config value")
			}
			if _, err := DecodeForwardConfig(text, 0); err != nil {
				return errors.New("批量修改未提交: " + err.Error())
			}
			if err := ValidateForwardTargets(model.ParseForwardRuleConfig(text)); err != nil {
				return errors.New("批量修改未提交: " + err.Error())
			}
			value = text
		default:
			return errors.New("批量修改未提交: unsupported batch column")
		}
		prepared = append(prepared, preparedUpdate{IDs: item.IDs, Column: item.Column, Value: value})
	}

	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if user != nil && !user.Admin {
			targetUID = int64(user.ID)
		}
		for _, up := range prepared {
			q := tx.Model(&model.ForwardRule{}).Where("id IN ?", up.IDs)
			if targetUID > 0 {
				q = q.Where("uid = ?", targetUID)
			}
			if up.Column == "config_patch" {
				if err := mergeForwardRuleTuning(tx, q, up.Value.(map[string]interface{})); err != nil {
					return err
				}
			} else if e := q.Update(up.Column, up.Value).Error; e != nil {
				return e
			}
		}
		if len(routeIDs) > 0 {
			var rules []model.ForwardRule
			q := tx.Select("id", "uid", "listen_port", "device_group_in", "device_group_out").Where("id IN ?", routeIDs)
			if targetUID > 0 {
				q = q.Where("uid = ?", targetUID)
			}
			if err := q.Find(&rules).Error; err != nil {
				return err
			}
			owners := make(map[int64]model.User)
			for _, rule := range rules {
				actor := user
				if targetUID == 0 && user != nil && user.Admin {
					owner, ok := owners[rule.UID]
					if !ok {
						if err := tx.Where("id = ?", rule.UID).First(&owner).Error; err != nil {
							return fmt.Errorf("无法读取规则 #%d 的用户: %w", rule.ID, err)
						}
						owners[rule.UID] = owner
					}
					actor = &owner
				}
				if err := validateForwardDeviceGroups(tx, actor, rule.UID, rule.DeviceGroupIn, rule.DeviceGroupOut); err != nil {
					return fmt.Errorf("规则 #%d: %w", rule.ID, err)
				}
				if changedEntrances[rule.ID] {
					if err := validateMovedForwardPort(tx, rule); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("批量修改未提交: %w", err)
	}

	GlobalNodeManager.ScheduleAllRulePlans()
	return nil
}

func validRuleTuningPatch(patch map[string]interface{}) bool {
	if len(patch) == 0 {
		return false
	}
	for key, value := range patch {
		if key == "dest_policy" {
			switch value {
			case "random", "round", "least_load", "ip_hash", "failover":
				continue
			}
			return false
		}
		num, ok := value.(float64)
		if !ok || num < 0 || num > 9e15 || math.Trunc(num) != num {
			return false
		}
		switch key {
		case "accept_proxy_protocol":
			if num > 1 {
				return false
			}
		case "proxy_protocol":
			if num > 3 {
				return false
			}
		case "speed_limit", "ip_limit", "connection_limit":
		default:
			return false
		}
	}
	return true
}

func mergeForwardRuleTuning(tx, selected *gorm.DB, patch map[string]interface{}) error {
	var rules []model.ForwardRule
	if err := selected.Select("id", "device_group_in", "listen_port", "config").Find(&rules).Error; err != nil {
		return err
	}
	_, appPatched := patch["accept_proxy_protocol"]
	updatedConfigs := make([]*model.ForwardRuleConfig, len(rules))
	for i, rule := range rules {
		config := rule.GetParsedConfig()
		config.MergeWithMap(patch)
		if err := ValidateForwardTargets(config); err != nil {
			return err
		}
		if err := tx.Model(&rule).Update("config", config.ToJSON()).Error; err != nil {
			return err
		}
		updatedConfigs[i] = config
	}
	if appPatched {
		groups := make(map[int64]model.DeviceGroup)
		for i, rule := range rules {
			if rule.DeviceGroupIn <= 0 || len(updatedConfigs[i].TLS) == 0 {
				continue
			}
			group, ok := groups[rule.DeviceGroupIn]
			if !ok {
				if err := tx.Select("id, port_range, config").First(&group, rule.DeviceGroupIn).Error; err != nil {
					return err
				}
				groups[rule.DeviceGroupIn] = group
			}
			if err := checkPortAndSNIConflictTx(tx, group, rule.ID, rule.ListenPort, updatedConfigs[i]); err != nil {
				return fmt.Errorf("规则 #%d: %w", rule.ID, err)
			}
		}
	}
	return nil
}

func validateMovedForwardPort(tx *gorm.DB, rule model.ForwardRule) error {
	var group model.DeviceGroup
	if err := tx.Select("id, port_range, config").First(&group, rule.DeviceGroupIn).Error; err != nil {
		return err
	}
	ruleCfg := rule.GetParsedConfig()
	if err := validateRuleTLSInboundPolicy(group, ruleCfg); err != nil {
		return err
	}
	if rule.ListenPort < 1 || rule.ListenPort > 65535 || !IsPortAllowed(rule.ListenPort, ParsePortRanges(group.PortRange)) {
		return fmt.Errorf("规则 #%d 的监听端口 %d 不在新入口允许范围内", rule.ID, rule.ListenPort)
	}
	if err := checkPortAndSNIConflictTx(tx, group, rule.ID, rule.ListenPort, ruleCfg); err != nil {
		return fmt.Errorf("规则 #%d: %w", rule.ID, err)
	}
	return nil
}

// BatchChangeRules 批量端口匹配修改规则 (Station 6)
func (s *forwardRuleService) BatchChangeRules(ctx context.Context, user *model.User, targetUID int64, req BatchChangeRequest) (int, int, error) {
	if req.DeviceGroupIn <= 0 {
		return 0, 0, errors.New("请先选择入口设备组")
	}

	db := model.DB.WithContext(ctx)
	inDG, err := loadForwardDeviceGroup(db, user, targetUID, req.DeviceGroupIn, "入口")
	if err != nil {
		return 0, 0, err
	}

	if strings.Count(req.Content, "\n") >= 128 {
		return 0, 0, errors.New("每次导入最多128行")
	}
	lines := strings.Split(req.Content, "\n")
	rejectedCount := 0
	updatedCount := 0

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		matchedPort := 0
		var lineMap map[string]interface{}
		var newTargets []string

		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			var err error
			lineMap, err = DecodeForwardConfig(line, 0)
			if err != nil {
				rejectedCount++
				continue
			}
			if lp, ok := lineMap["listen_port"].(float64); ok && lp > 0 {
				matchedPort = int(lp)
			}
		} else {
			sep := ","
			if !strings.Contains(line, ",") {
				if strings.Contains(line, " ") {
					sep = " "
				} else if strings.Contains(line, ":") {
					sep = ":"
				}
			}
			parts := strings.SplitN(line, sep, 2)
			if len(parts) >= 2 {
				if p, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil && p > 0 {
					matchedPort = p
					newTargets = []string{strings.TrimSpace(parts[1])}
				}
			}
		}

		if matchedPort <= 0 {
			continue
		}

		var rule model.ForwardRule
		err := model.DB.WithContext(ctx).Where("device_group_in = ? AND listen_port = ? AND uid = ?", req.DeviceGroupIn, matchedPort, targetUID).First(&rule).Error
		if err != nil {
			continue
		}

		oldRule := rule
		ruleCfg := rule.GetParsedConfig()

		if lineMap != nil {
			ruleCfg.MergeWithMap(lineMap)
			if n, ok := lineMap["name"].(string); ok && n != "" {
				rule.Name = n
			}
			if out, ok := lineMap["device_group_out"].(float64); ok && out > 0 {
				rule.DeviceGroupOut = int64(out)
			}
		} else if len(newTargets) > 0 {
			ruleCfg.Targets = newTargets
		}

		commonSettings := req.Config
		if req.JsonSettings != "" {
			commonSettings = req.JsonSettings
		}
		if commonSettings != "" {
			jsMap, err := DecodeForwardConfig(commonSettings, 0)
			if err != nil {
				rejectedCount++
				continue
			}
			ruleCfg.MergeWithMap(jsMap)
		}
		if err := ValidateForwardTargets(ruleCfg); err != nil {
			rejectedCount++
			continue
		}
		if err := validateForwardDeviceGroups(db, user, targetUID, rule.DeviceGroupIn, rule.DeviceGroupOut); err != nil {
			rejectedCount++
			continue
		}
		if err := validateRuleTLSInboundPolicy(inDG, ruleCfg); err != nil {
			rejectedCount++
			continue
		}
		if err := checkPortAndSNIConflictTx(db, inDG, rule.ID, rule.ListenPort, ruleCfg); err != nil {
			rejectedCount++
			continue
		}

		rule.Config = ruleCfg.ToJSON()
		if err := model.DB.WithContext(ctx).Save(&rule).Error; err == nil {
			updatedCount++
			GlobalNodeManager.PushRulesForForwardRule(&oldRule)
			GlobalNodeManager.PushRulesForForwardRule(&rule)
		} else {
			rejectedCount++
		}
	}

	return updatedCount, rejectedCount, nil
}
