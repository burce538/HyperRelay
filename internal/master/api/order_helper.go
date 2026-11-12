package api

import (
	"encoding/json"
	"fmt"
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// ParseOrderFilter 从请求上下文中提取并标准化订单检索与过滤规约 (供用户端订单与管理端订单中心复用 - Station 4, Station 12)
func ParseOrderFilter(c *gin.Context, explicitUID *int64) service.OrderFilter {
	filterJSON := c.Query("filter")
	var filterMap map[string]interface{}
	if filterJSON != "" {
		_ = json.Unmarshal([]byte(filterJSON), &filterMap)
	}

	getFilterVals := func(key string) []string {
		if v, ok := filterMap[key]; ok && v != nil {
			if arr, ok := v.([]interface{}); ok {
				var res []string
				for _, item := range arr {
					if item != nil {
						res = append(res, fmt.Sprintf("%v", item))
					}
				}
				return res
			} else if s, ok := v.(string); ok && s != "" {
				return []string{s}
			}
		}
		return nil
	}

	filter := service.OrderFilter{
		OrderKey:  c.Query("order"),
		OrderDesc: c.Query("desc") == "1" || c.Query("desc") == "true",
	}

	if explicitUID != nil {
		filter.UID = explicitUID
	} else if vals := getFilterVals("uid"); len(vals) > 0 && vals[0] != "" {
		if parsedUID, err := strconv.ParseInt(vals[0], 10, 64); err == nil {
			filter.UID = &parsedUID
		}
	} else if uidStr := c.Query("uid"); uidStr != "" {
		if parsedUID, err := strconv.ParseInt(uidStr, 10, 64); err == nil {
			filter.UID = &parsedUID
		}
	}

	if vals := getFilterVals("order_no"); len(vals) > 0 && vals[0] != "" {
		filter.OrderNo = vals[0]
	} else if orderNo := c.Query("order_no"); orderNo != "" {
		filter.OrderNo = orderNo
	}

	if vals := getFilterVals("message"); len(vals) > 0 && vals[0] != "" {
		filter.Message = vals[0]
	} else if msg := c.Query("message"); msg != "" {
		filter.Message = msg
	}

	if vals := getFilterVals("amount"); len(vals) > 0 && vals[0] != "" {
		filter.Amount = vals[0]
	} else if amt := c.Query("amount"); amt != "" {
		filter.Amount = amt
	}

	if vals := getFilterVals("type"); len(vals) > 0 {
		filter.Types = vals
	} else if oType := c.Query("type"); oType != "" {
		filter.Types = []string{oType}
	}

	if vals := getFilterVals("status"); len(vals) > 0 {
		filter.Statuses = vals
	} else if status := c.Query("status"); status != "" {
		filter.Statuses = []string{status}
	}

	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))
	filter.Page = page
	filter.Size = size

	return filter
}
