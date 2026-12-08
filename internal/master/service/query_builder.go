package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// PaginationSpec 统一分页参数规范 (Station 6, 10, 12, 14, 16)
type PaginationSpec struct {
	Page int
	Size int
}

// Apply 将分页参数安全应用至 GORM 查询
func (p PaginationSpec) Apply(query *gorm.DB) *gorm.DB {
	if p.Page > 0 && p.Size > 0 {
		offset := (p.Page - 1) * p.Size
		return query.Offset(offset).Limit(p.Size)
	}
	return query
}

// OrderSpec 统一动态排序规范 (Station 6, 10, 12, 14, 16)
type OrderSpec struct {
	Key     string
	Descend bool
}

// OrderDir 返回标准排序方向
func (o OrderSpec) OrderDir() string {
	if o.Descend {
		return "DESC"
	}
	return "ASC"
}

// ApplySafeOrder 白名单列名映射与安全排序拼接，杜绝非法注入
func ApplySafeOrder(query *gorm.DB, spec OrderSpec, allowedCols map[string]string, defaultOrder string) *gorm.DB {
	if spec.Key != "" {
		key := strings.ToLower(strings.TrimSpace(spec.Key))
		if colExpr, ok := allowedCols[key]; ok {
			query = query.Order(colExpr + " " + spec.OrderDir())
			if key != "id" && defaultOrder != "" {
				query = query.Order(defaultOrder)
			}
			return query
		}
	}
	if defaultOrder != "" {
		return query.Order(defaultOrder)
	}
	return query
}

// ParseSortDescend 判断前端传入的排序方向是否为倒序
func ParseSortDescend(sortType string) bool {
	s := strings.ToLower(strings.TrimSpace(sortType))
	return s == "desc" || s == "descend" || s == "1" || s == "true"
}

// ColumnFilterHandler 动态列头过滤器处理器函数
type ColumnFilterHandler func(db *gorm.DB, vals []interface{}) *gorm.DB

// ApplyJSONColumnFilters 解析并应用前端表格列头 JSON 过滤器 (Station 10, 12, 16)
func ApplyJSONColumnFilters(query *gorm.DB, filterJSON string, handlers map[string]ColumnFilterHandler) *gorm.DB {
	if strings.TrimSpace(filterJSON) == "" {
		return query
	}
	var rawFilters map[string]interface{}
	if err := json.Unmarshal([]byte(filterJSON), &rawFilters); err != nil {
		return query
	}

	for col, val := range rawFilters {
		handler, exists := handlers[strings.ToLower(col)]
		if !exists {
			continue
		}
		if arr, ok := val.([]interface{}); ok && len(arr) > 0 {
			query = handler(query, arr)
		}
	}
	return query
}

// MatchLike 构造统一的模糊搜索条件
func MatchLike(query *gorm.DB, column string, pattern string) *gorm.DB {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return query
	}
	return query.Where(fmt.Sprintf("%s LIKE ?", column), "%"+pattern+"%")
}
