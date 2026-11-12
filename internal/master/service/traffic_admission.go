package service

import (
	"errors"
	"sync"
	"time"

	"gorm.io/gorm"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/storage"
)

type trafficLimits struct{ streams, groupStreams, pending, groupPending, receipts int64 }

var trafficAdmissionLimits = trafficLimits{65536, 32, 4096, 256, 4096}
var masterSpaceProbe = storage.Probe
var masterStorageCache struct {
	sync.Mutex
	path      string
	at        time.Time
	space     storage.Space
	err       error
	protected bool
}

func masterTrafficSpace() error {
	v, ok := model.DB.Get("hyperrelay:database-file")
	if !ok {
		return nil
	} // remote DB space is not local
	path := v.(string)
	c := &masterStorageCache
	c.Lock()
	defer c.Unlock()
	if c.path != path || time.Since(c.at) >= 3*time.Second {
		if c.path != path {
			c.protected = false
		}
		c.path = path
		c.space, c.err = masterSpaceProbe(path)
		c.at = time.Now()
		if c.err == nil {
			if c.space.Available < 64<<20 || (c.space.InodesKnown && c.space.Inodes < 128) {
				c.protected = true
			}
			if c.space.Available >= 128<<20 && (!c.space.InodesKnown || c.space.Inodes >= 256) {
				c.protected = false
			}
		}
	}
	if c.err != nil || c.space.ReadOnly || c.protected {
		return errors.New("traffic storage protection")
	}
	return nil
}
func admitTrafficStream(tx *gorm.DB, group uint) error {
	var total, local int64
	if e := tx.Model(&model.TrafficStream{}).Count(&total).Error; e != nil {
		return e
	}
	if e := tx.Model(&model.TrafficStream{}).Where("device_group_id = ?", group).Count(&local).Error; e != nil {
		return e
	}
	if total >= trafficAdmissionLimits.streams || local >= trafficAdmissionLimits.groupStreams {
		return errors.New("traffic stream history budget exhausted")
	}
	return nil
}
func admitTrafficInbox(tx *gorm.DB, group uint) error {
	var total, local int64
	if e := tx.Model(&model.TrafficInbox{}).Where("applied = ?", false).Count(&total).Error; e != nil {
		return e
	}
	if e := tx.Model(&model.TrafficInbox{}).Where("device_group_id = ? AND applied = ?", group, false).Count(&local).Error; e != nil {
		return e
	}
	if total >= trafficAdmissionLimits.pending || local >= trafficAdmissionLimits.groupPending {
		return errors.New("traffic pending budget exhausted")
	}
	return nil
}

// Watermarks are never deleted. Detailed receipts are a bounded audit window;
// older replay payloads are ignored as already applied, not charged again.
func compactTrafficReceipts(tx *gorm.DB) error {
	var total int64
	if e := tx.Model(&model.TrafficInbox{}).Where("applied = ?", true).Count(&total).Error; e != nil {
		return e
	}
	n := total - trafficAdmissionLimits.receipts
	if n <= 0 {
		return nil
	}
	if n > 512 {
		n = 512
	}
	var rows []model.TrafficInbox
	if e := tx.Select("device_group_id,stream,sequence").Where("applied = ? AND sequence <= (SELECT through FROM traffic_streams WHERE traffic_streams.device_group_id = traffic_inboxes.device_group_id AND traffic_streams.stream = traffic_inboxes.stream)", true).Order("created_at ASC,device_group_id ASC,stream ASC,sequence ASC").Limit(int(n)).Find(&rows).Error; e != nil {
		return e
	}
	for _, r := range rows {
		if e := tx.Where("device_group_id = ? AND stream = ? AND sequence = ? AND applied = ?", r.DeviceGroupID, r.Stream, r.Sequence, true).Delete(&model.TrafficInbox{}).Error; e != nil {
			return e
		}
	}
	return nil
}
