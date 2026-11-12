package service

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"hyperrelay/internal/master/model"
)

// UserTrafficRankItem 用户流量排行项 (Station 7)
type UserTrafficRankItem struct {
	UID      uint   `json:"uid"`
	Username string `json:"username,omitempty"`
	Traffic  int64  `json:"traffic"`
}

// NodeTrafficRankItem 节点设备组流量排行项 (Station 7)
type NodeTrafficRankItem struct {
	GID     uint   `json:"gid"`
	Name    string `json:"name,omitempty"`
	Traffic int64  `json:"traffic"`
}

// AdminStatisticData 站长大盘全景统计数据模型 (Station 7)
type AdminStatisticData struct {
	TotalUsers               int64                 `json:"total_users"`
	UserCount                int64                 `json:"user_count"`
	TotalRules               int64                 `json:"total_rules"`
	TotalNodes               int64                 `json:"total_nodes"`
	IncomeToday              float64               `json:"income_today"`
	IncomeYesterday          float64               `json:"income_yesterday"`
	IncomeThisMonth          float64               `json:"income_this_month"`
	IncomeLastMonth          float64               `json:"income_last_month"`
	TotalTrafficToday        int64                 `json:"total_traffic_today"`
	TotalTrafficYesterday    int64                 `json:"total_traffic_yesterday"`
	UserTrafficRankToday     []UserTrafficRankItem `json:"user_traffic_rank_today"`
	UserTrafficRankYesterday []UserTrafficRankItem `json:"user_traffic_rank_yesterday"`
	NodeTrafficRankToday     []NodeTrafficRankItem `json:"node_traffic_rank_today"`
	NodeTrafficRankYesterday []NodeTrafficRankItem `json:"node_traffic_rank_yesterday"`
}

// StatisticService 统计与大盘领域服务接口 (Station 7)
type StatisticService interface {
	GetAdminStatistic(ctx context.Context, topUsersLimit int) (*AdminStatisticData, error)
}

type statisticService struct{}

var DefaultStatisticService StatisticService = &statisticService{}

// GetAdminStatistic 汇总站长大盘多维统计指标
func (s *statisticService) GetAdminStatistic(ctx context.Context, topUsersLimit int) (*AdminStatisticData, error) {
	if topUsersLimit <= 0 {
		topUsersLimit = 20
	}
	if topUsersLimit > 100 {
		topUsersLimit = 100
	}

	var totalUsers int64
	var totalRules int64
	var totalNodes int64
	model.DB.WithContext(ctx).Model(&model.User{}).Count(&totalUsers)
	model.DB.WithContext(ctx).Model(&model.ForwardRule{}).Count(&totalRules)
	model.DB.WithContext(ctx).Model(&model.DeviceGroup{}).Count(&totalNodes)

	// 计算充值金额统计 (从 orders 表按时间段精确汇总)
	now := time.Now()
	loc := now.Location()
	today := trafficDay(now)
	todayStart := today.Unix()
	yesterdayStart := today.AddDate(0, 0, -1).Unix()
	tomorrowStart := today.AddDate(0, 0, 1).Unix()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc).Unix()
	lastMonthStart := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, loc).Unix()

	var orders []struct {
		Amount    string
		PaidTime  int64
		OpenTime  int64
		CreatedAt time.Time
	}
	// Commission transfers share the wallet-deposit type in order history.
	// Their order-number prefix also identifies rows created by older releases.
	if err := model.DB.WithContext(ctx).Model(&model.Order{}).
		Where("type = ? AND status IN (?, 'paid') AND (paid_time >= ? OR open_time >= ? OR created_at >= ?)",
			DepositOrderType, OrderStatusFinished, lastMonthStart, lastMonthStart, time.Unix(lastMonthStart, 0)).
		Where("SUBSTR(COALESCE(order_no, ''), 1, ?) <> ?", len(affiliateTransferOrderPrefix), affiliateTransferOrderPrefix).
		Select("amount, paid_time, open_time, created_at").
		Find(&orders).Error; err != nil {
		return nil, err
	}

	incomeToday := 0.0
	incomeYesterday := 0.0
	incomeThisMonth := 0.0
	incomeLastMonth := 0.0

	for _, o := range orders {
		amt, err := strconv.ParseFloat(o.Amount, 64)
		if err != nil || amt <= 0 {
			continue
		}
		t := o.PaidTime
		if t <= 0 {
			t = o.OpenTime
		}
		if t <= 0 {
			t = o.CreatedAt.Unix()
		}

		if t >= tomorrowStart {
			continue
		}
		if t >= todayStart {
			incomeToday += amt
		} else if t >= yesterdayStart {
			incomeYesterday += amt
		}

		if t >= monthStart {
			incomeThisMonth += amt
		} else if t >= lastMonthStart && t < monthStart {
			incomeLastMonth += amt
		}
	}

	var stats []model.Statistic
	if err := model.DB.WithContext(ctx).Where("time >= ? AND time < ?", yesterdayStart, tomorrowStart).Find(&stats).Error; err != nil {
		return nil, err
	}
	var users []model.User
	if err := model.DB.WithContext(ctx).Select("id, username").Find(&users).Error; err != nil {
		return nil, err
	}
	var groups []model.DeviceGroup
	if err := model.DB.WithContext(ctx).Select("id, name, type, uid").Find(&groups).Error; err != nil {
		return nil, err
	}
	userNames := make(map[uint]string, len(users))
	for _, user := range users {
		userNames[user.ID] = user.Username
	}
	groupByID := make(map[uint]model.DeviceGroup, len(groups))
	for _, group := range groups {
		groupByID[group.ID] = group
	}
	todayStats := newTrafficDayStats()
	yesterdayStats := newTrafficDayStats()
	for _, stat := range stats {
		if stat.Time >= todayStart {
			todayStats.add(stat)
		} else {
			yesterdayStats.add(stat)
		}
	}

	return &AdminStatisticData{
		TotalUsers:               totalUsers,
		UserCount:                totalUsers,
		TotalRules:               totalRules,
		TotalNodes:               totalNodes,
		IncomeToday:              incomeToday,
		IncomeYesterday:          incomeYesterday,
		IncomeThisMonth:          incomeThisMonth,
		IncomeLastMonth:          incomeLastMonth,
		TotalTrafficToday:        todayStats.totalTraffic(groupByID),
		TotalTrafficYesterday:    yesterdayStats.totalTraffic(groupByID),
		UserTrafficRankToday:     todayStats.userRank(userNames, topUsersLimit),
		UserTrafficRankYesterday: yesterdayStats.userRank(userNames, topUsersLimit),
		NodeTrafficRankToday:     todayStats.nodeRank(groupByID, topUsersLimit),
		NodeTrafficRankYesterday: yesterdayStats.nodeRank(groupByID, topUsersLimit),
	}, nil
}

type trafficDayStats struct {
	total int64
	users map[uint]int64
	nodes map[uint]int64
}

func newTrafficDayStats() trafficDayStats {
	return trafficDayStats{users: make(map[uint]int64), nodes: make(map[uint]int64)}
}

func (s *trafficDayStats) add(row model.Statistic) {
	if row.Number <= 0 {
		return
	}
	if row.Type == "total_traffic" {
		s.total += int64(row.Number)
		return
	}
	id, err := strconv.ParseUint(row.Key, 10, strconv.IntSize)
	if err != nil || id == 0 {
		return
	}
	switch row.Type {
	case "user_traffic":
		s.users[uint(id)] += int64(row.Number)
	case "node_traffic":
		s.nodes[uint(id)] += int64(row.Number)
	}
}

func (s trafficDayStats) totalTraffic(groups map[uint]model.DeviceGroup) int64 {
	var users, ingress int64
	for _, traffic := range s.users {
		users += traffic
	}
	for id, traffic := range s.nodes {
		if group, ok := groups[id]; ok && (group.IsInbound() || group.IsSingleTunnel()) {
			ingress += traffic
		}
	}
	return max(s.total, users, ingress)
}

func (s trafficDayStats) userRank(names map[uint]string, limit int) []UserTrafficRankItem {
	items := make([]UserTrafficRankItem, 0, len(s.users))
	for id, traffic := range s.users {
		name := names[id]
		if name == "" {
			name = "用户"
		}
		items = append(items, UserTrafficRankItem{UID: id, Username: name, Traffic: traffic})
	}
	slices.SortFunc(items, func(a, b UserTrafficRankItem) int {
		return cmp.Or(cmp.Compare(b.Traffic, a.Traffic), cmp.Compare(a.UID, b.UID))
	})
	return items[:min(len(items), limit)]
}

func (s trafficDayStats) nodeRank(groups map[uint]model.DeviceGroup, limit int) []NodeTrafficRankItem {
	items := make([]NodeTrafficRankItem, 0, len(s.nodes))
	for id, traffic := range s.nodes {
		name := groups[id].Name
		if name == "" {
			name = "节点"
		}
		items = append(items, NodeTrafficRankItem{GID: id, Name: name, Traffic: traffic})
	}
	slices.SortFunc(items, func(a, b NodeTrafficRankItem) int {
		return cmp.Or(cmp.Compare(b.Traffic, a.Traffic), cmp.Compare(a.GID, b.GID))
	})
	return items[:min(len(items), limit)]
}
