package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"math"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
	"sort"
)

type trafficEntry struct {
	RuleID   uint
	Bytes    uint64
	UID      int64
	In       uint
	Out      uint
	InRatio  string
	OutRatio string
}

func AcceptTrafficBatch(group uint, expectedStream string, report protocol.RuleReportPayload) (protocol.TrafficAckPayload, error) {
	span := masterStage.receive.Begin()
	defer span.End()
	ack, err := acceptTrafficBatch(group, expectedStream, report)
	if err != nil && diagnostics.Enabled.Load() {
		masterTrafficObservations.receiveErrors.Add(1)
	}
	return ack, err
}

func acceptTrafficBatch(group uint, expectedStream string, report protocol.RuleReportPayload) (protocol.TrafficAckPayload, error) {
	ack := protocol.TrafficAckPayload{Stream: report.Stream, Sequence: report.Sequence, Receipt: "received"}
	decoded, e := hex.DecodeString(report.Stream)
	if e != nil || len(decoded) != 16 || report.Stream != expectedStream || report.Sequence == 0 || report.Sequence > math.MaxInt64 || len(report.Stats) > 4096 {
		return ack, errors.New("invalid traffic batch")
	}
	stats := append([]protocol.TrafficStatItem(nil), report.Stats...)
	sort.Slice(stats, func(i, j int) bool { return stats[i].RuleID < stats[j].RuleID })
	var total uint64
	for i, item := range stats {
		if item.RuleID == 0 || item.Bytes == 0 || item.Bytes > math.MaxInt64-total || (i > 0 && stats[i-1].RuleID == item.RuleID) {
			return ack, errors.New("invalid traffic totals")
		}
		total += item.Bytes
	}
	bytes, _ := json.Marshal(stats)
	digest := sha256.Sum256(bytes)
	fingerprint := hex.EncodeToString(digest[:])
	spaceErr := masterTrafficSpace()
	e = model.DB.Transaction(func(tx *gorm.DB) error {
		var key model.TrafficStream
		err := tx.Where("device_group_id = ? AND stream = ?", group, report.Stream).First(&key).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if spaceErr != nil {
				return spaceErr
			}
			if e := admitTrafficStream(tx, group); e != nil {
				return e
			}
			key = model.TrafficStream{DeviceGroupID: group, Stream: report.Stream}
			if e := tx.Create(&key).Error; e != nil {
				return e
			}
		} else if err != nil {
			return err
		}
		ack.AppliedThrough = key.Through

		if report.Sequence <= key.Through {
			var retained model.TrafficInbox
			result := tx.Where("device_group_id = ? AND stream = ? AND sequence = ?", group, report.Stream, report.Sequence).Limit(1).Find(&retained)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected > 0 {
				if retained.Digest != fingerprint {
					return errors.New("traffic batch identity reused with different payload")
				}
				_ = json.Unmarshal([]byte(retained.Rejected), &ack.Rejected)
			}
			ack.Receipt = "applied"
			return nil
		}
		if report.Sequence-key.Through > 256 {
			return errors.New("traffic batch exceeds reorder window")
		}
		var previous model.TrafficInbox
		query := tx.Where("device_group_id = ? AND stream = ? AND sequence = ?", group, report.Stream, report.Sequence).First(&previous)
		if query.Error == nil {
			if previous.Digest != fingerprint {
				return errors.New("traffic batch identity reused with different payload")
			}
			if previous.Applied {
				ack.Receipt = "applied"
			}
			_ = json.Unmarshal([]byte(previous.Rejected), &ack.Rejected)
			return nil
		}
		if !errors.Is(query.Error, gorm.ErrRecordNotFound) {
			return query.Error
		}
		if spaceErr != nil {
			return spaceErr
		}
		if e := admitTrafficInbox(tx, group); e != nil {
			return e
		}
		ids := make([]uint, 0, len(stats))
		for _, item := range stats {
			ids = append(ids, item.RuleID)
		}
		var rules []model.ForwardRule
		if len(ids) > 0 {
			if e := tx.Select("id,uid,device_group_in,device_group_out").Where("id IN ? AND device_group_in = ?", ids, group).Find(&rules).Error; e != nil {
				return e
			}
		}
		byID := make(map[uint]model.ForwardRule)
		groups := map[uint]bool{group: true}
		for _, r := range rules {
			byID[r.ID] = r
			if r.DeviceGroupOut > 0 {
				groups[uint(r.DeviceGroupOut)] = true
			}
		}
		groupIDs := make([]uint, 0, len(groups))
		for id := range groups {
			groupIDs = append(groupIDs, id)
		}
		var rows []model.DeviceGroup
		if e := tx.Select("id,ratio").Where("id IN ?", groupIDs).Find(&rows).Error; e != nil {
			return e
		}
		ratios := make(map[uint]string)
		for _, row := range rows {
			if len(row.Ratio) > 128 {
				return errors.New("traffic billing metadata exceeds limit")
			}
			ratios[row.ID] = row.Ratio
		}
		entries := make([]trafficEntry, 0, len(stats))
		for _, item := range stats {
			r, ok := byID[item.RuleID]
			if !ok {
				ack.Rejected = append(ack.Rejected, item.RuleID)
				continue
			}
			outRatio := "0"
			if r.DeviceGroupOut > 0 {
				outRatio = ratios[uint(r.DeviceGroupOut)]
			}
			entries = append(entries, trafficEntry{RuleID: r.ID, Bytes: item.Bytes, UID: r.UID, In: group, Out: uint(r.DeviceGroupOut), InRatio: ratios[group], OutRatio: outRatio})
		}
		payload, _ := json.Marshal(entries)
		rejected := ""
		if len(ack.Rejected) > 0 {
			data, _ := json.Marshal(ack.Rejected)
			rejected = string(data)
		}
		if len(payload)+len(rejected) > 2<<20 {
			return errors.New("traffic receipt storage exceeds limit")
		}
		receipt := model.TrafficInbox{DeviceGroupID: group, Stream: report.Stream, Sequence: report.Sequence, Digest: fingerprint, Entries: string(payload), Rejected: rejected}
		return tx.Create(&receipt).Error
	})
	return ack, e
}

func compactTrafficStream(tx *gorm.DB, group uint, stream string) error {
	var state model.TrafficStream
	if e := tx.Where("device_group_id = ? AND stream = ?", group, stream).First(&state).Error; e != nil {
		return e
	}
	for {
		var next model.TrafficInbox
		e := tx.Where("device_group_id = ? AND stream = ? AND sequence = ? AND applied = ?", group, stream, state.Through+1, true).First(&next).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			break
		}
		if e != nil {
			return e
		}
		state.Through++
	}
	if e := tx.Model(&model.TrafficStream{}).Where("device_group_id = ? AND stream = ?", group, stream).Update("through", state.Through).Error; e != nil {
		return e
	}
	// Keep recent digests/rejections, release applied payload storage. No pending
	// row or applied row beyond a contiguous gap may be removed.
	if e := tx.Model(&model.TrafficInbox{}).Where("device_group_id = ? AND stream = ? AND sequence <= ? AND applied = ?", group, stream, state.Through, true).Update("entries", "").Error; e != nil {
		return e
	}
	if state.Through > 64 {
		if e := tx.Where("device_group_id = ? AND stream = ? AND sequence <= ? AND applied = ?", group, stream, state.Through-64, true).Delete(&model.TrafficInbox{}).Error; e != nil {
			return e
		}
	}
	return compactTrafficReceipts(tx)
}
