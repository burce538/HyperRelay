package service

import (
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

// ParsePortRanges 解析端口范围字符串，如 "2000-65535,30000-50000" 或 "19020"
func ParsePortRanges(rangeStr string) [][2]int {
	var intervals [][2]int
	if strings.TrimSpace(rangeStr) == "" {
		return intervals
	}
	parts := strings.Split(rangeStr, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(p, "-") {
			bounds := strings.Split(p, "-")
			if len(bounds) == 2 {
				start, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
				end, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
				if err1 == nil && err2 == nil && start > 0 && end >= start {
					intervals = append(intervals, [2]int{start, end})
				}
			}
		} else {
			if single, err := strconv.Atoi(p); err == nil && single > 0 {
				intervals = append(intervals, [2]int{single, single})
			}
		}
	}
	return intervals
}

// IsPortAllowed 检查指定端口是否在允许的区间列表中
func IsPortAllowed(port int, intervals [][2]int) bool {
	if port < 0 || port > 65535 {
		return false
	}
	if len(intervals) == 0 {
		return true
	}
	for _, inv := range intervals {
		if port >= inv[0] && port <= inv[1] {
			return true
		}
	}
	return false
}

// AllocatePort 为指定入口设备组自动分配一个未被占用的可用端口
func AllocatePort(dgID int64, portRange string) int {
	return allocatePortTx(model.DB, dgID, portRange)
}

func allocatePortTx(db *gorm.DB, dgID int64, portRange string) int {
	intervals := ParsePortRanges(portRange)
	if len(intervals) == 0 {
		intervals = [][2]int{{19020, 19080}}
	}
	var occupied []int
	db.Model(&model.ForwardRule{}).Where("device_group_in = ?", dgID).Pluck("listen_port", &occupied)
	occupiedMap := make(map[int]bool, len(occupied))
	for _, p := range occupied {
		occupiedMap[p] = true
	}

	for _, inv := range intervals {
		for p := inv[0]; p <= inv[1] && p <= 65535; p++ {
			if p >= 1 && !occupiedMap[p] {
				return p
			}
		}
	}
	return 0
}
