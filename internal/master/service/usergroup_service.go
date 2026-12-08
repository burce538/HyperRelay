package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

var (
	ErrUserGroupNotFound  = errors.New("用户组不存在")
	ErrUserGroupIDExists  = errors.New("用户组 ID 已存在，请使用其他 ID")
	ErrUserGroupNameEmpty = errors.New("用户组名称不能为空")
)

type UserGroupItem struct {
	model.UserGroup
	UserCount int64 `json:"user_count"`
}

// UserGroupUpdateRequest 用户组更新强类型请求体 (Station 11)
type UserGroupUpdateRequest struct {
	Name      *string `json:"name"`
	ShowOrder *int    `json:"show_order"`
}

// UserGroupService 用户组领域服务接口 (Station 11)
type UserGroupService interface {
	ListGroups(ctx context.Context) ([]UserGroupItem, error)
	CreateGroup(ctx context.Context, customID *int64, name string) (*model.UserGroup, error)
	UpdateGroup(ctx context.Context, id int, req UserGroupUpdateRequest) error
	DeleteGroups(ctx context.Context, ids []uint) error
	UpdateGroupOrder(ctx context.Context, id uint, order int) error
}

type userGroupService struct{}

var DefaultUserGroupService UserGroupService = &userGroupService{}

// UpdateGroupOrder 更新用户组显示次序
func (s *userGroupService) UpdateGroupOrder(ctx context.Context, id uint, order int) error {
	return model.DB.WithContext(ctx).Model(&model.UserGroup{}).Where("id = ?", id).Update("show_order", order).Error
}

// ListGroups 列出所有用户组及绑定用户计数
func (s *userGroupService) ListGroups(ctx context.Context) ([]UserGroupItem, error) {
	var groups []model.UserGroup
	if err := model.DB.WithContext(ctx).Order("show_order ASC, id ASC").Find(&groups).Error; err != nil {
		return nil, err
	}

	res := make([]UserGroupItem, 0, len(groups))
	for _, g := range groups {
		var cnt int64
		model.DB.WithContext(ctx).Model(&model.User{}).Where("group_id = ?", g.ID).Count(&cnt)
		res = append(res, UserGroupItem{
			UserGroup: g,
			UserCount: cnt,
		})
	}
	return res, nil
}

// CreateGroup 创建用户组 (支持指定 customID)
func (s *userGroupService) CreateGroup(ctx context.Context, customID *int64, name string) (*model.UserGroup, error) {
	name = strings.TrimSpace(name)
	now := time.Now()

	if customID != nil && *customID >= 0 {
		var count int64
		model.DB.WithContext(ctx).Model(&model.UserGroup{}).Where("id = ?", *customID).Count(&count)
		if count > 0 {
			return nil, fmt.Errorf("用户组 ID %d 已存在，请使用其他 ID", *customID)
		}

		g := model.UserGroup{
			ID:        uint(*customID),
			Name:      name,
			ShowOrder: 0,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if *customID == 0 {
			if err := model.DB.WithContext(ctx).Exec("INSERT INTO user_groups (id, name, show_order, created_at, updated_at) VALUES (0, ?, 0, ?, ?)", name, now, now).Error; err != nil {
				return nil, fmt.Errorf("创建失败: %w", err)
			}
		} else {
			if err := model.DB.WithContext(ctx).Create(&g).Error; err != nil {
				return nil, fmt.Errorf("创建失败: %w", err)
			}
		}
		return &g, nil
	}

	g := model.UserGroup{
		Name:      name,
		ShowOrder: 0,
	}
	if err := model.DB.WithContext(ctx).Create(&g).Error; err != nil {
		return nil, fmt.Errorf("创建失败: %w", err)
	}
	return &g, nil
}

// UpdateGroup 更新用户组
func (s *userGroupService) UpdateGroup(ctx context.Context, id int, req UserGroupUpdateRequest) error {
	var group model.UserGroup
	if err := model.DB.WithContext(ctx).First(&group, id).Error; err != nil {
		return ErrUserGroupNotFound
	}

	cleanUpdates := make(map[string]interface{})
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			return ErrUserGroupNameEmpty
		}
		cleanUpdates["name"] = trimmed
	}
	if req.ShowOrder != nil {
		cleanUpdates["show_order"] = *req.ShowOrder
	}

	if len(cleanUpdates) > 0 {
		if err := model.DB.WithContext(ctx).Model(&group).Updates(cleanUpdates).Error; err != nil {
			return fmt.Errorf("更新失败: %w", err)
		}
	}
	return nil
}

// DeleteGroups 批量删除用户组 (安全级联：防删默认组 + 存量用户安全回退到默认组)
func (s *userGroupService) DeleteGroups(ctx context.Context, ids []uint) error {
	membersMoved := false
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, id := range ids {
			// 系统默认组 (ID <= 1) 严禁删除
			if id <= 1 {
				continue
			}
			// 将绑定至被删除组的用户平滑迁移至默认组 1，杜绝外键孤立
			result := tx.Model(&model.User{}).Where("group_id = ?", id).Update("group_id", 1)
			if result.Error != nil {
				return result.Error
			}
			membersMoved = membersMoved || result.RowsAffected > 0
			if err := tx.Delete(&model.UserGroup{}, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && membersMoved {
		GlobalNodeManager.ScheduleAllRulePlans()
	}
	return err
}
