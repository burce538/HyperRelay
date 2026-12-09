package service

import (
	"errors"
	"math"
	"strconv"
	"time"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const userRawTrafficStatistic = "user_raw_traffic"

func legacyTrafficEntries(tx *gorm.DB, batch map[uint]uint64) ([]trafficEntry, error) {
	ids := make([]uint, 0, len(batch))
	for id := range batch {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var rules []model.ForwardRule
	if e := tx.Where("id IN ?", ids).Find(&rules).Error; e != nil {
		return nil, e
	}
	groups := make(map[uint]bool)
	for _, r := range rules {
		groups[uint(r.DeviceGroupIn)] = true
		if r.DeviceGroupOut > 0 {
			groups[uint(r.DeviceGroupOut)] = true
		}
	}
	gids := make([]uint, 0, len(groups))
	for id := range groups {
		gids = append(gids, id)
	}
	var rows []model.DeviceGroup
	if len(gids) > 0 {
		if e := tx.Where("id IN ?", gids).Find(&rows).Error; e != nil {
			return nil, e
		}
	}
	ratios := make(map[uint]string)
	for _, row := range rows {
		ratios[row.ID] = row.Ratio
	}
	entries := make([]trafficEntry, 0, len(rules))
	for _, r := range rules {
		outRatio := "0"
		if r.DeviceGroupOut > 0 {
			outRatio = ratios[uint(r.DeviceGroupOut)]
		}
		entries = append(entries, trafficEntry{r.ID, batch[r.ID], r.UID, uint(r.DeviceGroupIn), uint(r.DeviceGroupOut), ratios[uint(r.DeviceGroupIn)], outRatio})
	}
	return entries, nil
}
var errTrafficCounterOverflow = errors.New("traffic counter exceeds database range")

func addUsage(batch map[uint]uint64, id uint, n uint64) error {
	if n > math.MaxInt64-batch[id] {
		return errTrafficCounterOverflow
	}
	batch[id] += n
	return nil
}
func applyTrafficEntries(tx *gorm.DB, entries []trafficEntry) error {
	ids := make([]uint, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.RuleID)
	}
	if len(ids) == 0 {
		return nil
	}
	var rules []model.ForwardRule
	if e := tx.Where("id IN ?", ids).Find(&rules).Error; e != nil {
		return e
	}
	carries := make(map[uint]string)
	present := make(map[uint]bool)
	for _, r := range rules {
		carries[r.ID] = r.BillingRemainder
		present[r.ID] = true
	}
	ruleBatch := make(map[uint]uint64)
	groups := make(map[uint]uint64)
	users := make(map[uint]uint64)
	rawUsers := make(map[uint]uint64)
	for _, entry := range entries {
		n, next, e := billableBytes(entry.Bytes, entry.InRatio, entry.OutRatio, carries[entry.RuleID])
		if e != nil {
			return e
		}
		carries[entry.RuleID] = next
		if e = addUsage(ruleBatch, entry.RuleID, entry.Bytes); e != nil {
			return e
		}
		if entry.In > 0 {
			if e = addUsage(groups, entry.In, entry.Bytes); e != nil {
				return e
			}
		}
		if entry.Out > 0 {
			if e = addUsage(groups, entry.Out, entry.Bytes); e != nil {
				return e
			}
		}
		if entry.UID > 0 {
			if e = addUsage(users, uint(entry.UID), n); e != nil {
				return e
			}
			if e = addUsage(rawUsers, uint(entry.UID), entry.Bytes); e != nil {
				return e
			}
		}
	}
	for id, n := range ruleBatch {
		if !present[id] {
			continue
		}
		result := tx.Model(&model.ForwardRule{}).Where("id = ? AND traffic_used <= ?", id, uint64(math.MaxInt64)-n).Updates(map[string]interface{}{"traffic_used": gorm.Expr("traffic_used + ?", n), "billing_remainder": carries[id]})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("rule usage overflow or disappeared")
		}
	}
	day := trafficDay(time.Now())
	stats := make([]model.Statistic, 0, len(groups)+2*len(users))
	for id, n := range groups {
		var group model.DeviceGroup
		if e := tx.First(&group, id).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				continue
			}
			return e
		}
		if group.TrafficUsed > math.MaxInt64-int64(n) {
			return errors.New("group usage overflow")
		}
		if e := tx.Model(&model.DeviceGroup{}).Where("id = ?", id).Update("traffic_used", gorm.Expr("traffic_used + ?", n)).Error; e != nil {
			return e
		}
		if n > 0 {
			stats = append(stats, model.Statistic{Type: "node_traffic", Key: strconv.FormatUint(uint64(id), 10), Time: day.Unix(), Number: float64(n)})
		}
	}
	for id, n := range users {
		var user model.User
		if e := tx.First(&user, id).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				continue
			}
			return e
		}
		if user.TrafficUsed > math.MaxInt64-int64(n) {
			return errors.New("user usage overflow")
		}
		if e := tx.Model(&model.User{}).Where("id = ?", id).Update("traffic_used", gorm.Expr("traffic_used + ?", n)).Error; e != nil {
			return e
		}
		if n > 0 {
			stats = append(stats, model.Statistic{Type: "user_traffic", Key: strconv.FormatUint(uint64(id), 10), Time: day.Unix(), Number: float64(n)})
		}
		if raw := rawUsers[id]; raw > 0 {
			stats = append(stats, model.Statistic{Type: userRawTrafficStatistic, Key: strconv.FormatUint(uint64(id), 10), Time: day.Unix(), Number: float64(raw)})
		}
	}
	if len(stats) == 0 {
		return nil
	}
	// Commit dashboard counters in the same transaction as the receipt and usage.
	addIncoming := "number + excluded.number"
	if tx.Dialector.Name() == "mysql" {
		addIncoming = "number + VALUES(number)"
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "type"}, {Name: "key"}, {Name: "time"}},
		DoUpdates: clause.Assignments(map[string]any{"number": gorm.Expr(addIncoming)}),
	}).CreateInBatches(stats, 128).Error
}

func trafficDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}
