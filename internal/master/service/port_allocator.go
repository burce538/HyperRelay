package service

import (
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

// PortRangeEntry 表示端口范围中的一个区间，支持普通区间 (public == local) 与 NAT 映射 (public -> local)。
// 例如 "30001-30050->10001-10050" 或 "23456->10001"。
type PortRangeEntry struct {
	PublicStart int
	PublicEnd   int
	LocalStart  int
	LocalEnd    int
}

// ParsePortMappings 严格解析端口范围及 NAT 端口映射语法。
// 空字符串返回 nil, nil（表示不限制端口范围且无映射）。
func ParsePortMappings(rangeStr string) ([]PortRangeEntry, error) {
	trimmed := strings.TrimSpace(rangeStr)
	if trimmed == "" {
		return nil, nil
	}
	parseBounds := func(token string) (int, int, error) {
		token = strings.TrimSpace(token)
		if token == "" {
			return 0, 0, fmt.Errorf("端口范围包含空项")
		}
		if strings.Contains(token, "-") {
			bounds := strings.Split(token, "-")
			if len(bounds) != 2 {
				return 0, 0, fmt.Errorf("端口区间格式无效: %s", token)
			}
			start, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil || start < 1 || end > 65535 || end < start {
				return 0, 0, fmt.Errorf("端口区间超出 1-65535 或起止无效: %s", token)
			}
			return start, end, nil
		}
		single, err := strconv.Atoi(token)
		if err != nil || single < 1 || single > 65535 {
			return 0, 0, fmt.Errorf("端口号无效: %s", token)
		}
		return single, single, nil
	}

	var entries []PortRangeEntry
	parts := strings.Split(trimmed, ",")
	for _, rawPart := range parts {
		p := strings.TrimSpace(rawPart)
		if p == "" {
			continue
		}
		if strings.Contains(p, "->") {
			sides := strings.Split(p, "->")
			if len(sides) != 2 {
				return nil, fmt.Errorf("NAT 端口映射格式无效（应为 公网端口->本机端口）: %s", p)
			}
			pubStart, pubEnd, err := parseBounds(sides[0])
			if err != nil {
				return nil, fmt.Errorf("NAT 公网端口格式错误 (%s): %w", p, err)
			}
			locStart, locEnd, err := parseBounds(sides[1])
			if err != nil {
				return nil, fmt.Errorf("NAT 本机端口格式错误 (%s): %w", p, err)
			}
			if (pubEnd - pubStart) != (locEnd - locStart) {
				return nil, fmt.Errorf("NAT 端口映射公网区间与本机区间长度不一致: %s（公网 %d 个，本机 %d 个）", p, pubEnd-pubStart+1, locEnd-locStart+1)
			}
			entries = append(entries, PortRangeEntry{
				PublicStart: pubStart,
				PublicEnd:   pubEnd,
				LocalStart:  locStart,
				LocalEnd:    locEnd,
			})
		} else {
			start, end, err := parseBounds(p)
			if err != nil {
				return nil, err
			}
			entries = append(entries, PortRangeEntry{
				PublicStart: start,
				PublicEnd:   end,
				LocalStart:  start,
				LocalEnd:    end,
			})
		}
	}

	// 若包含 NAT 映射，校验不存在两个不同的公网端口映射到同一个本机端口
	hasMapped := false
	for _, e := range entries {
		if e.PublicStart != e.LocalStart {
			hasMapped = true
			break
		}
	}
	if hasMapped {
		// 检查区间级别冲突：如果区间 A 与区间 B 的 local 区间有交集，且交集处映射的 public 不同，则冲突
		for i := 0; i < len(entries); i++ {
			for j := i + 1; j < len(entries); j++ {
				a, b := entries[i], entries[j]
				lo := a.LocalStart
				if b.LocalStart > lo {
					lo = b.LocalStart
				}
				hi := a.LocalEnd
				if b.LocalEnd < hi {
					hi = b.LocalEnd
				}
				if lo <= hi {
					pubA := a.PublicStart + (lo - a.LocalStart)
					pubB := b.PublicStart + (lo - b.LocalStart)
					if pubA != pubB {
						return nil, fmt.Errorf("NAT 端口映射冲突：公网端口 %d 与 %d 同时映射到本机端口 %d", pubA, pubB, lo)
					}
				}
			}
		}
	}

	return entries, nil
}

// ValidatePortRange 校验设备组 port_range 字段是否合法（含 NAT 映射语法）。
func ValidatePortRange(rangeStr string) error {
	_, err := ParsePortMappings(rangeStr)
	return err
}

// HasPortMapping 检查端口范围配置中是否包含公网->本机端口偏移映射。
func HasPortMapping(rangeStr string) bool {
	entries, err := ParsePortMappings(rangeStr)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.PublicStart != e.LocalStart {
			return true
		}
	}
	return false
}

// ResolveLocalListenPort 根据入口设备组的 port_range 将公网展示端口翻译为节点本机实际监听端口。
// 若未配置 NAT 映射或无匹配映射项，原样返回 publicPort。
func ResolveLocalListenPort(publicPort int, rangeStr string) int {
	if publicPort < 1 || publicPort > 65535 || strings.TrimSpace(rangeStr) == "" {
		return publicPort
	}
	entries, err := ParsePortMappings(rangeStr)
	if err != nil {
		return publicPort
	}
	for _, e := range entries {
		if publicPort >= e.PublicStart && publicPort <= e.PublicEnd {
			return e.LocalStart + (publicPort - e.PublicStart)
		}
	}
	return publicPort
}

// ParsePortRanges 解析端口范围字符串，如 "2000-65535,30000-50000"、"19020" 或 "30001-30050->10001-10050"。
// 返回允许的公网端口区间列表。
func ParsePortRanges(rangeStr string) [][2]int {
	if strings.TrimSpace(rangeStr) == "" {
		return nil
	}
	if entries, err := ParsePortMappings(rangeStr); err == nil {
		intervals := make([][2]int, 0, len(entries))
		for _, e := range entries {
			intervals = append(intervals, [2]int{e.PublicStart, e.PublicEnd})
		}
		return intervals
	}
	// 兼容容错回退（历史脏数据）
	var intervals [][2]int
	parts := strings.Split(rangeStr, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if idx := strings.Index(p, "->"); idx >= 0 {
			p = strings.TrimSpace(p[:idx])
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
	occupiedLocal := make(map[int]bool, len(occupied))
	for _, p := range occupied {
		occupiedMap[p] = true
		occupiedLocal[ResolveLocalListenPort(p, portRange)] = true
	}

	for _, inv := range intervals {
		for p := inv[0]; p <= inv[1] && p <= 65535; p++ {
			if p >= 1 && !occupiedMap[p] && !occupiedLocal[ResolveLocalListenPort(p, portRange)] {
				return p
			}
		}
	}
	return 0
}
