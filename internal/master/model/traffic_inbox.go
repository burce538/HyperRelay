package model

import "time"

type TrafficStream struct {
	DeviceGroupID uint   `gorm:"primaryKey;autoIncrement:false"`
	Stream        string `gorm:"primaryKey;size:32"`
	Through       uint64
}

func (TrafficStream) TableName() string { return "traffic_streams" }

type TrafficInbox struct {
	DeviceGroupID uint   `gorm:"primaryKey;autoIncrement:false"`
	Stream        string `gorm:"primaryKey;size:32"`
	Sequence      uint64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt     time.Time
	Digest        string
	Entries       string
	Rejected      string
	Applied       bool `gorm:"index"`
}

func (TrafficInbox) TableName() string { return "traffic_inboxes" }
