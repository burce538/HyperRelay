package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"gorm.io/gorm"
	"hyperrelay/internal/master/model"
)

// Persist the producer even before its first business batch. An accidental new
// state directory/token namespace must not silently replace an existing ledger.
func bindTrafficProducer(group uint, stream string) (owner string, through uint64, err error) {
	decoded, e := hex.DecodeString(stream)
	if e != nil || len(decoded) != 16 {
		return "", 0, errors.New("invalid traffic producer")
	}
	spaceErr := masterTrafficSpace()
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		var key model.KV
		e := tx.Where("key = ?", "traffic-owner-v1").First(&key).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			if spaceErr != nil {
				return spaceErr
			}
			var nonce [16]byte
			if _, e := rand.Read(nonce[:]); e != nil {
				return e
			}
			key = model.KV{Key: "traffic-owner-v1", Value: hex.EncodeToString(nonce[:])}
			if e := tx.Create(&key).Error; e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		if b, e := hex.DecodeString(key.Value); e != nil || len(b) != 16 {
			return errors.New("invalid traffic owner identity")
		}
		owner = key.Value
		var state model.TrafficStream
		e = tx.Where("device_group_id = ? AND stream = ?", group, stream).First(&state).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			var count int64
			if e := tx.Model(&model.TrafficStream{}).Where("device_group_id = ?", group).Count(&count).Error; e != nil {
				return e
			}
			if count > 0 {
				var dg model.DeviceGroup
				if err := tx.Select("id, allow_stream_replace").First(&dg, group).Error; err != nil || !dg.AllowStreamReplace {
					return errors.New("unrecognized traffic producer: migrate existing state explicitly")
				}
				// Rebind authorized by token reset/replacement: drop previously bound streams without unapplied batches.
				if err := tx.Where(
					"device_group_id = ? AND NOT EXISTS (SELECT 1 FROM traffic_inboxes WHERE traffic_inboxes.device_group_id = traffic_streams.device_group_id AND traffic_inboxes.stream = traffic_streams.stream AND traffic_inboxes.applied = ?)",
					group, false,
				).Delete(&model.TrafficStream{}).Error; err != nil {
					return err
				}
			}
			if spaceErr != nil {
				return spaceErr
			}
			if e := admitTrafficStream(tx, group); e != nil {
				return e
			}
			state = model.TrafficStream{DeviceGroupID: group, Stream: stream}
			if e := tx.Create(&state).Error; e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		if e := tx.Model(&model.DeviceGroup{}).Where("id = ? AND allow_stream_replace = ?", group, true).Update("allow_stream_replace", false).Error; e != nil {
			return e
		}
		through = state.Through
		return nil
	})
	return
}
