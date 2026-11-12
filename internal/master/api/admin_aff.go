package api

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminAffLogList 管理员返利/邀请记录列表 (Station 16)
func HandleAdminAffLogList(c *gin.Context) {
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

	filter := service.AffLogFilter{
		OrderKey:  c.Query("order"),
		OrderDesc: c.Query("desc") == "1" || c.Query("desc") == "true",
	}

	if vals := getFilterVals("uid"); len(vals) > 0 && vals[0] != "" {
		if uid, err := strconv.ParseInt(vals[0], 10, 64); err == nil {
			filter.UID = &uid
		}
	} else if uidStr := c.Query("uid"); uidStr != "" {
		if uid, err := strconv.ParseInt(uidStr, 10, 64); err == nil {
			filter.UID = &uid
		}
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

	res, total, err := service.DefaultAffiliateService.ListAffLogs(c.Request.Context(), filter)
	if err != nil {
		Fail(c, "查询返利记录失败: "+err.Error())
		return
	}

	SuccessPage(c, res, total)
}

// HandleAdminAffLogAccounting 手动返佣记账 (Station 16)
func HandleAdminAffLogAccounting(c *gin.Context) {
	var req struct {
		UID     int64       `json:"uid"`
		Message string      `json:"message"`
		Amount  interface{} `json:"amount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.UID <= 0 {
		Fail(c, "参数错误")
		return
	}

	var amt float64
	switch v := req.Amount.(type) {
	case float64:
		amt = v
	case float32:
		amt = float64(v)
	case int:
		amt = float64(v)
	case int64:
		amt = float64(v)
	case string:
		amt, _ = strconv.ParseFloat(v, 64)
	}

	if err := service.DefaultAffiliateService.ManualAccounting(c.Request.Context(), req.UID, amt, req.Message); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "记账成功")
}

// HandleAdminAffLogDelete 删除返利记录 (Station 16)
func HandleAdminAffLogDelete(c *gin.Context) {
	bodyBytes, _ := io.ReadAll(c.Request.Body)
	var ids []uint
	var objReq struct {
		IDs []uint `json:"ids"`
	}
	if err := json.Unmarshal(bodyBytes, &objReq); err == nil && len(objReq.IDs) > 0 {
		ids = objReq.IDs
	} else if err := json.Unmarshal(bodyBytes, &ids); err == nil {
		// parsed as []uint
	}

	if err := service.DefaultAffiliateService.DeleteAffLogs(c.Request.Context(), ids); err != nil {
		Fail(c, "删除失败: "+err.Error())
		return
	}
	SuccessMsg(c, "删除成功")
}
