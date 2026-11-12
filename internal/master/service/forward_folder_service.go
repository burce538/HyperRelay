package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RuleFolderItem 规则文件夹项 (Station 6)
type RuleFolderItem struct {
	ID        uint      `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	UID       int64     `json:"uid"`
	Name      string    `json:"name"`
	ItemCount int64     `json:"item_count"`
}

// CheckForwardFolder 校验文件夹归属与可用性
func CheckForwardFolder(db *gorm.DB, uid int64, folderID uint) error {
	if folderID == 0 {
		return nil
	}
	var folder model.ForwardRuleFolder
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ?", uid).First(&folder, folderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrForwardFolder
		}
		return err
	}
	return nil
}

// InsertForwardRule 插入规则并关联文件夹
func InsertForwardRule(db *gorm.DB, rule *model.ForwardRule, folderID uint) error {
	if folderID == 0 {
		return db.Create(rule).Error
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := CheckForwardFolder(tx, rule.UID, folderID); err != nil {
			return err
		}
		if err := tx.Create(rule).Error; err != nil {
			return err
		}
		return tx.Create(&model.ForwardRuleFolderRel{FolderID: folderID, RuleID: rule.ID}).Error
	})
}

// ListRuleFolders 获取指定用户的规则文件夹列表及未分类计数 (Station 6)
func (s *forwardRuleService) ListRuleFolders(ctx context.Context, targetUID int64) ([]RuleFolderItem, int64, error) {
	var folders []model.ForwardRuleFolder
	if err := model.DB.WithContext(ctx).Where("uid = ?", targetUID).Order("id ASC").Find(&folders).Error; err != nil {
		return nil, 0, err
	}

	folderItems := make([]RuleFolderItem, 0, len(folders))
	for _, f := range folders {
		var cnt int64
		model.DB.WithContext(ctx).Table("forward_rule_folder_rels").
			Joins("JOIN forward_rules ON forward_rules.id = forward_rule_folder_rels.rule_id").
			Where("forward_rule_folder_rels.folder_id = ? AND forward_rules.uid = ?", f.ID, targetUID).
			Count(&cnt)

		folderItems = append(folderItems, RuleFolderItem{
			ID:        f.ID,
			CreatedAt: f.CreatedAt,
			UpdatedAt: f.UpdatedAt,
			UID:       f.UID,
			Name:      f.Name,
			ItemCount: cnt,
		})
	}

	var totalRules int64
	model.DB.WithContext(ctx).Model(&model.ForwardRule{}).Where("uid = ?", targetUID).Count(&totalRules)

	var boundCount int64
	model.DB.WithContext(ctx).Table("forward_rule_folder_rels").
		Joins("JOIN forward_rules ON forward_rules.id = forward_rule_folder_rels.rule_id").
		Where("forward_rules.uid = ?", targetUID).
		Distinct("forward_rule_folder_rels.rule_id").
		Count(&boundCount)

	unclassifiedCount := totalRules - boundCount
	if unclassifiedCount < 0 {
		unclassifiedCount = 0
	}

	return folderItems, unclassifiedCount, nil
}

// SaveRuleFolder 创建或保存规则分组文件夹 (Station 6)
func (s *forwardRuleService) SaveRuleFolder(ctx context.Context, user *model.User, targetUID int64, id uint, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("分组名称不能为空")
	}

	if id > 0 {
		var existing model.ForwardRuleFolder
		if err := model.DB.WithContext(ctx).First(&existing, id).Error; err == nil {
			if user != nil && (user.Admin || existing.UID == targetUID) {
				existing.Name = name
				return model.DB.WithContext(ctx).Save(&existing).Error
			}
		}
	} else {
		folder := model.ForwardRuleFolder{
			UID:  targetUID,
			Name: name,
		}
		return model.DB.WithContext(ctx).Create(&folder).Error
	}
	return nil
}

// DeleteRuleFolders 批量删除规则文件夹 (Station 6)
func (s *forwardRuleService) DeleteRuleFolders(ctx context.Context, user *model.User, targetUID int64, ids []uint) error {
	if len(ids) == 0 {
		return errors.New("请先选择要删除的分组")
	}

	for _, id := range ids {
		var folder model.ForwardRuleFolder
		if err := model.DB.WithContext(ctx).First(&folder, id).Error; err == nil {
			if user != nil && (user.Admin || folder.UID == targetUID) {
				model.DB.WithContext(ctx).Delete(&folder)
				model.DB.WithContext(ctx).Where("folder_id = ?", id).Delete(&model.ForwardRuleFolderRel{})
			}
		}
	}
	return nil
}

// BindRulesToFolder 绑定规则至文件夹 (Station 6)
func (s *forwardRuleService) BindRulesToFolder(ctx context.Context, user *model.User, targetUID int64, folderID uint, itemIDs []uint) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := CheckForwardFolder(tx, targetUID, folderID); err != nil {
			return err
		}
		var validRules []model.ForwardRule
		query := tx.Where("id IN ?", itemIDs)
		if user != nil && (!user.Admin || folderID != 0) {
			query = query.Where("uid = ?", targetUID)
		}
		if err := query.Find(&validRules).Error; err != nil {
			return err
		}
		if len(validRules) == 0 {
			return nil
		}
		ids := make([]uint, 0, len(validRules))
		for _, rule := range validRules {
			ids = append(ids, rule.ID)
		}
		if err := tx.Where("rule_id IN ?", ids).Delete(&model.ForwardRuleFolderRel{}).Error; err != nil {
			return err
		}
		if folderID == 0 {
			return nil
		}
		relations := make([]model.ForwardRuleFolderRel, 0, len(ids))
		for _, id := range ids {
			relations = append(relations, model.ForwardRuleFolderRel{FolderID: folderID, RuleID: id})
		}
		return tx.Create(&relations).Error
	})
}
