package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
)

var (
	ErrDeviceGroupNotFound     = errors.New("节点不存在")
	ErrDeviceGroupUnauthorized = errors.New("无权操作该设备组")
	ErrSingleTunnelDisabled    = errors.New("当前站点未开放单端隧道功能")
	ErrSingleTunnelQuota       = errors.New("单端隧道创建数量已达上限 (最多 50 个)")
	ErrDeviceGroupNameEmpty    = errors.New("设备组名称不能为空")
)

// DeviceGroupServerItem 节点在线遥测项
type DeviceGroupServerItem struct {
	ID      uint   `json:"id"`
	Name    string `json:"name"`
	Handle  string `json:"handle"`
	Online  bool   `json:"online"`
	IP      string `json:"ip"`
	Version string `json:"version"`
}

// DeviceGroupItem 设备组出参实体
type DeviceGroupItem struct {
	model.DeviceGroup
	Type            string                  `json:"type"`
	Servers         []DeviceGroupServerItem `json:"servers"`
	DisplayNum      int                     `json:"display_num"`
	DisplayProtocol string                  `json:"display_protocol,omitempty"`
	AllowTargets    string                  `json:"allow_targets,omitempty"`
}

// DeviceGroupListOption 设备组列表查询规约
type DeviceGroupListOption struct {
	CurrentUser *model.User
	TargetUser  *model.User
	IsUserQuery bool
	FolderIDStr string
}

// DeviceGroupSaveRequest 设备组创建强类型请求体 (Station 5, Station 15)
type DeviceGroupSaveRequest struct {
	Name          string      `json:"name"`
	Type          string      `json:"type"`
	Ratio         interface{} `json:"ratio"`
	EnableForGID  interface{} `json:"enable_for_gid"`
	ConnectHost   string      `json:"connect_host"`
	PortRange     string      `json:"port_range"`
	AllowedOut    string      `json:"allowed_out"`
	AllowedIn     string      `json:"allowed_in"`
	Note          string      `json:"note"`
	DownSec       *int        `json:"down_sec"`
	FallbackGroup *int64      `json:"fallback_group"`
	HideStatus    *int        `json:"hide_status"`
	ShowOrder     *int        `json:"show_order"`
	Token         string      `json:"token"`
	Config        interface{} `json:"config"`
	FolderID      uint        `json:"folder_id"`
}

// ToModel 将请求体转换为数据库实体
func (r *DeviceGroupSaveRequest) ToModel() model.DeviceGroup {
	var group model.DeviceGroup
	group.Name = strings.TrimSpace(r.Name)
	group.Type = r.Type
	if r.Ratio != nil {
		switch rf := r.Ratio.(type) {
		case float64:
			if rf >= 0 {
				group.Ratio = fmt.Sprintf("%.2f", rf)
			} else {
				group.Ratio = "1.0"
			}
		case string:
			if s := strings.TrimSpace(rf); s != "" {
				group.Ratio = s
			} else {
				group.Ratio = "1.0"
			}
		default:
			group.Ratio = "1.0"
		}
	} else {
		group.Ratio = "1.0"
	}
	if r.EnableForGID != nil {
		group.EnableForGID = fmt.Sprintf("%v", r.EnableForGID)
	}
	group.ConnectHost = r.ConnectHost
	group.PortRange = r.PortRange
	group.AllowedOut = r.AllowedOut
	group.AllowedIn = r.AllowedIn
	group.Note = r.Note
	if r.DownSec != nil {
		group.DownSec = *r.DownSec
	} else {
		group.DownSec = 30
	}
	if r.FallbackGroup != nil {
		group.FallbackGroup = *r.FallbackGroup
	}
	if r.HideStatus != nil {
		group.HideStatus = *r.HideStatus
	}
	if r.ShowOrder != nil {
		group.ShowOrder = *r.ShowOrder
	}
	group.Token = r.Token
	if r.Config != nil {
		switch c := r.Config.(type) {
		case string:
			group.Config = c
		default:
			if b, err := json.Marshal(c); err == nil {
				group.Config = string(b)
			}
		}
	}
	return group
}

// DeviceGroupUpdateRequest 设备组更新强类型请求体 (Station 5, Station 15)
type DeviceGroupUpdateRequest struct {
	Name          *string     `json:"name"`
	Type          *string     `json:"type"`
	Ratio         interface{} `json:"ratio"`
	EnableForGID  interface{} `json:"enable_for_gid"`
	ConnectHost   *string     `json:"connect_host"`
	PortRange     *string     `json:"port_range"`
	AllowedOut    *string     `json:"allowed_out"`
	AllowedIn     *string     `json:"allowed_in"`
	Note          *string     `json:"note"`
	DownSec       *int        `json:"down_sec"`
	FallbackGroup *int64      `json:"fallback_group"`
	HideStatus    *int        `json:"hide_status"`
	ShowOrder     *int        `json:"show_order"`
	Config        interface{} `json:"config"`
}

// ToUpdatesMap 将更新请求体转换为字段字典
func (r *DeviceGroupUpdateRequest) ToUpdatesMap() map[string]interface{} {
	updates := make(map[string]interface{})
	if r.Name != nil {
		updates["name"] = strings.TrimSpace(*r.Name)
	}
	if r.Type != nil {
		updates["type"] = *r.Type
	}
	if r.Ratio != nil {
		updates["ratio"] = fmt.Sprintf("%v", r.Ratio)
	}
	if r.EnableForGID != nil {
		updates["enable_for_gid"] = fmt.Sprintf("%v", r.EnableForGID)
	}
	if r.ConnectHost != nil {
		updates["connect_host"] = *r.ConnectHost
	}
	if r.PortRange != nil {
		updates["port_range"] = *r.PortRange
	}
	if r.AllowedOut != nil {
		updates["allowed_out"] = *r.AllowedOut
	}
	if r.AllowedIn != nil {
		updates["allowed_in"] = *r.AllowedIn
	}
	if r.Note != nil {
		updates["note"] = *r.Note
	}
	if r.DownSec != nil {
		updates["down_sec"] = *r.DownSec
	}
	if r.FallbackGroup != nil {
		updates["fallback_group"] = *r.FallbackGroup
	}
	if r.HideStatus != nil {
		updates["hide_status"] = *r.HideStatus
	}
	if r.ShowOrder != nil {
		updates["show_order"] = *r.ShowOrder
	}
	if r.Config != nil {
		updates["config"] = r.Config
	}
	return updates
}

// ClientDebugConfigDTO 节点/设备组调试配置出参实体 (Station 15)
type ClientDebugConfigDTO struct {
	DeviceGroup    model.DeviceGroup      `json:"device_group"`
	ParsedConfig   map[string]interface{} `json:"parsed_config"`
	Rules          []model.ForwardRule    `json:"rules"`
	RulesCount     int                    `json:"rules_count"`
	IsOnline       bool                   `json:"is_online"`
	OnlineCount    int                    `json:"online_count"`
	ConnectedNode  *ConnectedNode         `json:"connected_node"`
	ConnectedNodes []*ConnectedNode       `json:"connected_nodes,omitempty"`
}

// DeviceGroupService 设备组与网络节点领域服务接口 (Station 5, Station 15)
type DeviceGroupService interface {
	ListDeviceGroups(ctx context.Context, opt DeviceGroupListOption) ([]DeviceGroupItem, error)
	CreateDeviceGroup(ctx context.Context, currentUser *model.User, group *model.DeviceGroup, folderID uint, isUserRoute bool) (*model.DeviceGroup, error)
	UpdateDeviceGroup(ctx context.Context, currentUser *model.User, id int, req DeviceGroupUpdateRequest) (*model.DeviceGroup, error)
	DeleteDeviceGroups(ctx context.Context, currentUser *model.User, ids []uint) error
	ResetToken(ctx context.Context, currentUser *model.User, id int) (string, error)
	ResetTraffic(ctx context.Context, currentUser *model.User, ids []uint) error
	ListGroupFolders(ctx context.Context) ([]DeviceGroupFolderItem, int64, error)
	SaveGroupFolder(ctx context.Context, id uint, name string) error
	DeleteGroupFolders(ctx context.Context, ids []uint) error
	BindGroupsToFolder(ctx context.Context, folderID uint, itemIDs []uint) error
	GetClientDebugConfig(ctx context.Context, token string) (*ClientDebugConfigDTO, error)
	UpdateGroupOrder(ctx context.Context, user *model.User, folderID int, id uint, order int) error
}

type deviceGroupService struct{}

var DefaultDeviceGroupService DeviceGroupService = &deviceGroupService{}

// CreateDeviceGroup 创建设备组/单端隧道节点
func (s *deviceGroupService) CreateDeviceGroup(ctx context.Context, currentUser *model.User, group *model.DeviceGroup, folderID uint, isUserRoute bool) (*model.DeviceGroup, error) {
	group.Name = strings.TrimSpace(group.Name)
	if group.Name == "" {
		return nil, ErrDeviceGroupNameEmpty
	}

	if isUserRoute && (currentUser != nil && !currentUser.Admin) {
		if !currentUser.AllowDevice {
			siteInfo, err := DefaultConfigService.GetSiteInfo(ctx)
			if err != nil {
				return nil, err
			}
			if !siteInfo.AllowSingleTunnel {
				return nil, ErrSingleTunnelDisabled
			}
		}
		var userTunnelCount int64
		model.DB.WithContext(ctx).Model(&model.DeviceGroup{}).Where("uid = ?", currentUser.ID).Count(&userTunnelCount)
		if userTunnelCount >= 50 {
			return nil, ErrSingleTunnelQuota
		}
		// Keep administrative routing and telemetry settings at their defaults on self-service creation.
		*group = model.DeviceGroup{
			Name: group.Name, Type: model.DGTypeOutboundByUser, ConnectHost: group.ConnectHost,
			Note: group.Note, DownSec: group.DownSec, FallbackGroup: group.FallbackGroup,
			ShowOrder: group.ShowOrder, Config: group.Config,
		}
	}

	if isUserRoute || group.Type == "" {
		group.Type = model.DGTypeOutboundByUser
	}
	if currentUser != nil && (group.UID == 0 || isUserRoute) {
		group.UID = int64(currentUser.ID)
	}

	group.Type = group.NormalizedType()
	if err := ValidatePortRange(group.PortRange); err != nil {
		return nil, err
	}
	if !group.IsOutbound() {
		group.FallbackGroup = 0
	} else if group.FallbackGroup != 0 {
		if err := validateFallbackGroup(ctx, currentUser, 0, group.FallbackGroup); err != nil {
			return nil, err
		}
	}

	if group.Token == "" {
		group.Token = middleware.GenerateToken()
	}
	if group.Config == "" {
		group.Config = "{}"
	}
	if err := model.CreateDeviceGroupWithPlan(model.DB.WithContext(ctx), group); err != nil {
		return nil, fmt.Errorf("创建失败: %w", err)
	}

	if folderID > 0 {
		model.DB.WithContext(ctx).Create(&model.DeviceGroupFolderRel{
			FolderID: folderID,
			DGID:     group.ID,
		})
	}

	SyncChainOutbounds(group)
	return group, nil
}

// UpdateDeviceGroup 更新设备组配置
func (s *deviceGroupService) UpdateDeviceGroup(ctx context.Context, currentUser *model.User, id int, req DeviceGroupUpdateRequest) (*model.DeviceGroup, error) {
	var group model.DeviceGroup
	if err := model.DB.WithContext(ctx).First(&group, id).Error; err != nil {
		return nil, ErrDeviceGroupNotFound
	}

	if currentUser != nil && !currentUser.Admin && group.UID != int64(currentUser.ID) {
		return nil, ErrDeviceGroupUnauthorized
	}

	updates := req.ToUpdatesMap()
	if currentUser != nil && !currentUser.Admin {
		for field := range updates {
			switch field {
			case "name", "connect_host", "note", "down_sec", "fallback_group", "show_order", "config":
			default:
				delete(updates, field)
			}
		}
	}

	if nameVal, exists := updates["name"]; exists {
		nameStr := strings.TrimSpace(fmt.Sprintf("%v", nameVal))
		if nameStr == "" {
			return nil, ErrDeviceGroupNameEmpty
		}
		updates["name"] = nameStr
	}

	finalType := group.Type
	if typeVal, exists := updates["type"]; exists {
		if t, ok := typeVal.(string); ok && t != "" {
			tmp := model.DeviceGroup{Type: t}
			norm := tmp.NormalizedType()
			updates["type"] = norm
			finalType = norm
		}
	}
	finalDG := model.DeviceGroup{Type: finalType}
	if !finalDG.IsOutbound() {
		updates["fallback_group"] = 0
	} else if fbRaw, exists := updates["fallback_group"]; exists {
		fbID, ok := parseFallbackGroupID(fbRaw)
		if !ok {
			return nil, ErrDeviceGroupUnauthorized
		}
		if err := validateFallbackGroup(ctx, currentUser, group.ID, fbID); err != nil {
			return nil, err
		}
		updates["fallback_group"] = fbID
	}

	if prRaw, exists := updates["port_range"]; exists {
		if prStr, ok := prRaw.(string); ok {
			if err := ValidatePortRange(prStr); err != nil {
				return nil, err
			}
		}
	}

	if cfgRaw, exists := updates["config"]; exists {
		text, ok := cfgRaw.(string)
		if !ok {
			bytes, err := json.Marshal(cfgRaw)
			if err != nil {
				return nil, errors.New("配置格式无效")
			}
			text = string(bytes)
		}
		var object map[string]interface{}
		if strings.TrimSpace(text) != "" && (json.Unmarshal([]byte(text), &object) != nil || object == nil) {
			return nil, errors.New("配置必须是 JSON 对象")
		}
		updates["config"] = text
	}

	previousToken := group.Token
	if err := model.UpdateDeviceGroupWithPlan(model.DB.WithContext(ctx), &group, updates); err != nil {
		return nil, fmt.Errorf("保存配置失败: %w", err)
	}

	if err := model.DB.WithContext(ctx).First(&group, id).Error; err != nil {
		return nil, errors.New("读取配置失败")
	}

	if group.Token != previousToken {
		_ = model.DB.WithContext(ctx).Model(&group).Update("allow_stream_replace", true).Error
		GlobalNodeManager.DisconnectDeviceGroup(group.ID)
	}
	SyncChainOutbounds(&group)
	GlobalNodeManager.PushRulesForDeviceGroup(group.ID)
	GlobalNodeManager.CheckAndPushFailoverRules(group.ID)

	return &group, nil
}

// DeleteDeviceGroups 批量删除设备组
func (s *deviceGroupService) DeleteDeviceGroups(ctx context.Context, currentUser *model.User, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		var group model.DeviceGroup
		if err := model.DB.WithContext(ctx).First(&group, id).Error; err == nil {
			if currentUser == nil || currentUser.Admin || group.UID == int64(currentUser.ID) {
				if err := model.DB.WithContext(ctx).Delete(&group).Error; err != nil {
					return err
				}
				GlobalNodeManager.DisconnectDeviceGroup(group.ID)
				GlobalNodeManager.CheckAndPushFailoverRules(group.ID)
				model.DB.WithContext(ctx).Where("group_id = ?", id).Delete(&model.ChainOutbound{})
				model.DB.WithContext(ctx).Where("dg_id = ?", id).Delete(&model.DeviceGroupFolderRel{})
				model.DB.WithContext(ctx).Where("device_group_id = ?", id).Delete(&model.TrafficStream{})
			}
		}
	}
	return nil
}

// ResetToken 重置设备组接入 Token
func (s *deviceGroupService) ResetToken(ctx context.Context, currentUser *model.User, id int) (string, error) {
	var group model.DeviceGroup
	if err := model.DB.WithContext(ctx).First(&group, id).Error; err != nil {
		return "", ErrDeviceGroupNotFound
	}
	if currentUser != nil && !currentUser.Admin && group.UID != int64(currentUser.ID) {
		return "", ErrDeviceGroupUnauthorized
	}

	newToken := middleware.GenerateToken()
	if err := model.DB.WithContext(ctx).Model(&group).Updates(map[string]interface{}{
		"token":                newToken,
		"allow_stream_replace": true,
	}).Error; err != nil {
		return "", errors.New("重置失败")
	}
	GlobalNodeManager.DisconnectDeviceGroup(group.ID)
	GlobalNodeManager.CheckAndPushFailoverRules(group.ID)
	return newToken, nil
}

// ResetTraffic 清空设备组累计流量
func (s *deviceGroupService) ResetTraffic(ctx context.Context, currentUser *model.User, ids []uint) error {
	if len(ids) == 0 {
		return errors.New("请选择要清空流量的设备组")
	}
	query := model.DB.WithContext(ctx).Model(&model.DeviceGroup{}).Where("id IN ?", ids)
	if currentUser != nil && !currentUser.Admin {
		query = query.Where("uid = ?", currentUser.ID)
	}
	return query.Update("traffic_used", 0).Error
}

// ListDeviceGroups 规约查询设备组/单端隧道列表并执行用户组白名单及节点权限隔离
func (s *deviceGroupService) ListDeviceGroups(ctx context.Context, opt DeviceGroupListOption) ([]DeviceGroupItem, error) {
	var groups []model.DeviceGroup
	folderIDStr := opt.FolderIDStr
	if folderIDStr == "unbound" || folderIDStr == "0" {
		if err := model.DB.WithContext(ctx).Where("id NOT IN (SELECT dg_id FROM device_group_folder_rels)").Order("show_order ASC, id ASC").Find(&groups).Error; err != nil {
			return nil, err
		}
	} else if fID, err := strconv.Atoi(folderIDStr); err == nil && fID > 0 {
		if err := model.DB.WithContext(ctx).Table("device_groups").
			Joins("JOIN device_group_folder_rels ON device_group_folder_rels.dg_id = device_groups.id").
			Where("device_group_folder_rels.folder_id = ?", fID).
			Order("device_group_folder_rels.show_order ASC, device_groups.show_order ASC, device_groups.id ASC").
			Find(&groups).Error; err != nil {
			return nil, err
		}
	} else {
		if err := model.DB.WithContext(ctx).Order("show_order ASC, id ASC").Find(&groups).Error; err != nil {
			return nil, err
		}
	}

	viewer := opt.CurrentUser
	var deployableGroups []model.DeviceGroup
	for _, g := range groups {
		if opt.IsUserQuery && (opt.CurrentUser == nil || !opt.CurrentUser.Admin) {
			if !canViewDevice(opt.CurrentUser, g) {
				continue
			}
		} else if opt.TargetUser != nil {
			if g.IsSingleTunnel() && g.UID != int64(opt.TargetUser.ID) && g.UID != 0 {
				continue
			}
		}
		if viewer != nil && (viewer.Admin || (g.IsSingleTunnel() && g.UID == int64(viewer.ID))) {
			deployableGroups = append(deployableGroups, g)
		}
	}
	var allowTargetsByGroup map[uint]string
	if len(deployableGroups) > 0 {
		allowTargetsByGroup = computeDeviceGroupAllowTargets(ctx, deployableGroups)
	}

	res := make([]DeviceGroupItem, 0, len(groups))
	for _, g := range groups {
		if g.Config == "" {
			g.Config = "{}"
		}

		groupType := g.FullType()
		displayProto := g.GetParsedConfig().Protocol
		g.DisplayProtocol = displayProto

		// 用户端查询时，仅展示属于该用户的单端出口或公共出口/入口
		if opt.IsUserQuery && (opt.CurrentUser == nil || !opt.CurrentUser.Admin) {
			if !canViewDevice(opt.CurrentUser, g) {
				continue
			}
		} else if opt.TargetUser != nil {
			// 管理员代理某用户查询时，过滤掉属于其他用户的私有单端出口
			if g.IsSingleTunnel() {
				if g.UID != int64(opt.TargetUser.ID) && g.UID != 0 {
					continue
				}
			}
		}

		servers := make([]DeviceGroupServerItem, 0)
		allNodes := GlobalNodeManager.GetNodesByToken(g.Token)
		multi := len(allNodes) > 1
		for _, node := range allNodes {
			if !node.Online {
				continue
			}
			label := g.Name
			if multi && node.Hostname != "" {
				label = fmt.Sprintf("%s (%s)", g.Name, node.Hostname)
			}
			servers = append(servers, DeviceGroupServerItem{
				ID:      node.ID,
				Name:    label,
				Handle:  node.Handle(multi),
				Online:  true,
				IP:      node.RemoteIP,
				Version: node.Version,
			})
		}

		allowTargets := ""
		if viewer == nil || (!viewer.Admin && !(g.IsSingleTunnel() && g.UID == int64(viewer.ID))) {
			g.Token = ""
			g.Config = publicDeviceGroupConfig(g.Config)
			for index := range servers {
				servers[index].IP = ""
				servers[index].Version = ""
			}
		} else if allowTargetsByGroup != nil {
			allowTargets = allowTargetsByGroup[g.ID]
		}

		res = append(res, DeviceGroupItem{
			DeviceGroup:     g,
			Type:            groupType,
			Servers:         servers,
			DisplayNum:      len(servers),
			DisplayProtocol: displayProto,
			AllowTargets:    allowTargets,
		})
	}

	return res, nil
}

// The rule editor needs routing flags for shared groups. Private node
// configuration can contain outbound proxy credentials.
func publicDeviceGroupConfig(raw string) string {
	var config map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return "{}"
	}
	public := make(map[string]json.RawMessage)
	for _, key := range []string{
		"protocol", "direct_policy", "direct", "disable_udp", "tls_inbound_policy",
		"blocked_protocol", "blocked_host", "blocked_path", "allowed_host", "disable_mux", "reverse_group",
	} {
		if value, ok := config[key]; ok {
			public[key] = value
		}
	}
	encoded, _ := json.Marshal(public)
	return string(encoded)
}

// ListGroupFolders 获取设备组文件夹列表 (委托至 DeviceGroupFolderService)
func (s *deviceGroupService) ListGroupFolders(ctx context.Context) ([]DeviceGroupFolderItem, int64, error) {
	return DefaultDeviceGroupFolderService.ListGroupFolders(ctx)
}

// SaveGroupFolder 创建或更新设备组文件夹 (委托至 DeviceGroupFolderService)
func (s *deviceGroupService) SaveGroupFolder(ctx context.Context, id uint, name string) error {
	return DefaultDeviceGroupFolderService.SaveGroupFolder(ctx, id, name)
}

// DeleteGroupFolders 批量删除设备组文件夹 (委托至 DeviceGroupFolderService)
func (s *deviceGroupService) DeleteGroupFolders(ctx context.Context, ids []uint) error {
	return DefaultDeviceGroupFolderService.DeleteGroupFolders(ctx, ids)
}

// BindGroupsToFolder 绑定或解绑设备组到文件夹 (委托至 DeviceGroupFolderService)
func (s *deviceGroupService) BindGroupsToFolder(ctx context.Context, folderID uint, itemIDs []uint) error {
	return DefaultDeviceGroupFolderService.BindGroupsToFolder(ctx, folderID, itemIDs)
}

// GetClientDebugConfig 获取指定节点/设备组的实时调试配置与规则列表 (Station 15)
func (s *deviceGroupService) GetClientDebugConfig(ctx context.Context, token string) (*ClientDebugConfigDTO, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("缺少 token 参数")
	}

	var dg model.DeviceGroup
	if err := model.DB.WithContext(ctx).Where("token = ?", token).First(&dg).Error; err != nil {
		return nil, errors.New("未找到对应的设备组或 Token 无效")
	}

	var rules []model.ForwardRule
	model.DB.WithContext(ctx).Where("device_group_in = ? OR device_group_out = ?", dg.ID, dg.ID).Find(&rules)

	allNodes := GlobalNodeManager.GetNodesByToken(token)
	var onlineNodes []*ConnectedNode
	for _, n := range allNodes {
		if n.Online {
			onlineNodes = append(onlineNodes, n)
		}
	}
	var primary *ConnectedNode
	if len(onlineNodes) > 0 {
		primary = onlineNodes[0]
	}
	isOnline := len(onlineNodes) > 0

	var parsedConfig map[string]interface{}
	if dg.Config != "" {
		_ = json.Unmarshal([]byte(dg.Config), &parsedConfig)
	}

	return &ClientDebugConfigDTO{
		DeviceGroup:    dg,
		ParsedConfig:   parsedConfig,
		Rules:          rules,
		RulesCount:     len(rules),
		IsOnline:       isOnline,
		OnlineCount:    len(onlineNodes),
		ConnectedNode:  primary,
		ConnectedNodes: onlineNodes,
	}, nil
}

// UpdateGroupOrder 更新设备组拖拽显示次序
func (s *deviceGroupService) UpdateGroupOrder(ctx context.Context, user *model.User, folderID int, id uint, order int) error {
	if folderID > 0 {
		if user != nil && !user.Admin {
			return ErrDeviceGroupUnauthorized
		}
		return model.DB.WithContext(ctx).Model(&model.DeviceGroupFolderRel{}).
			Where("folder_id = ? AND dg_id = ?", folderID, id).
			Update("show_order", order).Error
	}
	db := model.DB.WithContext(ctx).Model(&model.DeviceGroup{}).Where("id = ?", id)
	if user != nil && !user.Admin {
		db = db.Where("uid = ?", user.ID)
	}
	return db.Update("show_order", order).Error
}

func parseFallbackGroupID(raw interface{}) (int64, bool) {
	switch v := raw.(type) {
	case int64:
		return v, true
	case int:
		return int64(v), true
	case uint:
		return int64(v), true
	case float64:
		if v != float64(int64(v)) {
			return 0, false
		}
		return int64(v), true
	default:
		return 0, false
	}
}

func validateFallbackGroup(ctx context.Context, currentUser *model.User, selfID uint, fallbackID int64) error {
	if fallbackID == 0 {
		return nil
	}
	if fallbackID < 0 || (selfID > 0 && uint(fallbackID) == selfID) {
		return ErrDeviceGroupUnauthorized
	}
	var fallback model.DeviceGroup
	if err := model.DB.WithContext(ctx).First(&fallback, fallbackID).Error; err != nil {
		return ErrDeviceGroupUnauthorized
	}
	if !fallback.IsOutbound() {
		return ErrDeviceGroupUnauthorized
	}
	if currentUser != nil && !currentUser.Admin {
		if err := checkForwardDeviceAccess(currentUser, int64(currentUser.ID), fallback, "出口"); err != nil {
			return ErrDeviceGroupUnauthorized
		}
	}
	return nil
}
