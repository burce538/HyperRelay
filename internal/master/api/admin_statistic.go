package api

import (
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminStatistic 统计总览 (供 /#/admin/main 仪表盘渲染图表与卡片) (Station 7)
func HandleAdminStatistic(c *gin.Context) {
	topUsersLimit := 20
	if q := c.Query("top_users"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			topUsersLimit = n
		}
	}

	data, err := service.DefaultStatisticService.GetAdminStatistic(c.Request.Context(), topUsersLimit)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, data)
}
