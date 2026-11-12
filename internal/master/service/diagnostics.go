package service

import (
	"context"
	"encoding/json"
	"gorm.io/gorm"
	"sync/atomic"
	"time"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/diagnostics"
)

var masterTrafficObservations struct {
	receiveErrors, appliedBatches, applyErrors atomic.Uint64
}

type MasterTrafficStats struct {
	Available               bool                               `json:"available"`
	BootID                  string                             `json:"boot_id"`
	SampledAtMS             int64                              `json:"sampled_at_ms"`
	AgeMS                   int64                              `json:"age_ms"`
	Sequence                uint64                             `json:"sequence"`
	Stale                   bool                               `json:"stale"`
	DurationMS              int64                              `json:"duration_ms"`
	DurationNS              uint64                             `json:"duration_ns"`
	BudgetMS                int64                              `json:"budget_ms"`
	InFlight                bool                               `json:"in_flight"`
	InFlightMS              int64                              `json:"in_flight_ms"`
	OverBudget              bool                               `json:"over_budget"`
	Timings                 map[string]diagnostics.TimingStats `json:"timings,omitempty"`
	ReceiptSemantics        string                             `json:"receipt_semantics"`
	LocalStorageKnown       bool                               `json:"local_storage_known"`
	StorageAdmissionAllowed bool                               `json:"storage_admission_allowed"`
	StorageSampleAvailable  bool                               `json:"storage_sample_available"`
	StorageAgeMS            int64                              `json:"storage_age_ms"`
	StorageStale            bool                               `json:"storage_stale"`
	Streams                 int64                              `json:"streams"`
	StreamLimit             int64                              `json:"stream_limit"`
	RetainedReceipts        int64                              `json:"retained_receipts"`
	ReceiptLimit            int64                              `json:"receipt_limit"`
	PendingLimit            int64                              `json:"pending_limit"`
	DBDriver                string                             `json:"db_driver"`
	DBMaxOpen               int                                `json:"db_max_open"`
	DBInUse                 int                                `json:"db_in_use"`
	DBWaitCount             int64                              `json:"db_wait_count"`
	DBWaitNS                int64                              `json:"db_wait_ns"`
	ReceiveErrors           uint64                             `json:"receive_errors"`
	AppliedBatches          uint64                             `json:"applied_batches"`
	ApplyErrors             uint64                             `json:"apply_errors"`
	PendingBatches          int64                              `json:"pending_batches"`
	PendingOldestMS         int64                              `json:"pending_oldest_ms"`
	QueryOK                 bool                               `json:"query_ok"`
}

func collectMasterTrafficDiagnostics(ctx context.Context, db *gorm.DB) *MasterTrafficStats {
	db = db.WithContext(ctx)
	s := &MasterTrafficStats{ReceiveErrors: masterTrafficObservations.receiveErrors.Load(), AppliedBatches: masterTrafficObservations.appliedBatches.Load(), ApplyErrors: masterTrafficObservations.applyErrors.Load()}
	s.DBDriver = db.Dialector.Name()
	s.ReceiptSemantics = "durable_receive"
	path, known := db.Get("hyperrelay:database-file")
	s.LocalStorageKnown = known
	if !known {
		s.StorageAdmissionAllowed = true
	} else if masterStorageCache.TryLock() {
		c := &masterStorageCache
		if c.path == path.(string) && !c.at.IsZero() {
			s.StorageSampleAvailable = true
			s.StorageAgeMS = time.Since(c.at).Milliseconds()
			s.StorageStale = time.Since(c.at) > 10*time.Second
			s.StorageAdmissionAllowed = c.err == nil && !c.protected && !c.space.ReadOnly
		}
		c.Unlock()
	}
	s.StreamLimit = trafficAdmissionLimits.streams
	s.ReceiptLimit = trafficAdmissionLimits.receipts
	s.PendingLimit = trafficAdmissionLimits.pending
	if e := db.Model(&model.TrafficStream{}).Count(&s.Streams).Error; e != nil {
		return s
	}
	if e := db.Model(&model.TrafficInbox{}).Where("applied = ?", true).Count(&s.RetainedReceipts).Error; e != nil {
		return s
	}
	if pool, e := db.DB(); e == nil {
		stats := pool.Stats()
		s.DBMaxOpen = stats.MaxOpenConnections
		s.DBInUse = stats.InUse
		s.DBWaitCount = stats.WaitCount
		s.DBWaitNS = int64(stats.WaitDuration)
	}
	if e := db.Model(&model.TrafficInbox{}).Where("applied = ?", false).Count(&s.PendingBatches).Error; e != nil {
		return s
	}
	if s.PendingBatches > 0 {
		var row model.TrafficInbox
		if e := db.Where("applied = ?", false).Order("created_at ASC").First(&row).Error; e != nil {
			return s
		}
		s.PendingOldestMS = time.Since(row.CreatedAt).Milliseconds()
	}
	s.QueryOK = true
	return s
}
func validDiagnostics(s *diagnostics.Snapshot, boot string) bool {
	if s == nil || s.Version != 1 || s.BootID != boot || len(s.Rules) > 256 || len(s.Pools) > 128 {
		return false
	}
	if s.RulesTotal < 0 || s.PoolsTotal < 0 || len(s.NativeStorage) > 10 || len(s.Timings) > 9 || len(s.Buffers) > 3 {
		return false
	}
	for name := range s.NativeStorage {
		switch name {
		case "other", "packet_buffers", "stream_frames", "smux_buffers", "smux_state", "sorter_metadata", "datagram_queues", "closed_cid", "reserved_state", "sent_history":
		default:
			return false
		}
		if s.NativeStorage[name] < 0 {
			return false
		}
	}
	for name, v := range s.Timings {
		switch name {
		case "control_queue", "rule_build", "rule_close", "reconcile", "plan_complete", "outbound_prepare", "control_auth", "checkpoint", "ack_persist":
		default:
			return false
		}
		if v.Active < 0 {
			return false
		}
	}
	for name := range s.Buffers {
		switch name {
		case "udp_buffer_bytes", "udp_sessions", "quic_receive_bytes":
		default:
			return false
		}
	}
	if r := s.Resources; r != nil {
		if len(r.Work) > 4 {
			return false
		}
		for name := range r.Work {
			switch name {
			case "tcp_work", "authorized_udp", "listeners", "provider_physical":
			default:
				return false
			}
		}
	}
	if c := s.Collection; c != nil {
		if len(c.Missing) > 6 || c.AgeMS < 0 || c.InFlightMS < 0 || c.DurationMS < 0 || c.BudgetMS < 0 || c.BudgetMS > 60000 || c.IntervalMS < 0 || c.IntervalMS > 60000 {
			return false
		}
		seen := make(map[string]bool, len(c.Missing))
		for _, name := range c.Missing {
			switch name {
			case "details_budget", "rules", "security_reclaim", "outbound_reclaim", "pools", "traffic":
			default:
				return false
			}
			if seen[name] {
				return false
			}
			seen[name] = true
		}
	}
	for _, p := range s.Pools {
		if len(p.Slots) > 64 || len(p.Protocol) > 16 || len(p.Timings) > 2 {
			return false
		}
		switch p.Protocol {
		case "", "http", "ws", "tls_simple", "quic", "smux", "tls", "tcp":
		default:
			return false
		}
		for name, v := range p.Timings {
			if (name != "physical_dial" && name != "logical_open") || v.Active < 0 {
				return false
			}
		}
		for _, slot := range p.Slots {
			switch slot.State {
			case "", "busy", "empty", "closed", "closing", "connected":
			default:
				return false
			}
		}
	}
	for _, r := range s.Rules {
		switch r.State {
		case "", "preparing", "running", "paused", "stopping", "reclaim_pending":
		default:
			return false
		}
	}
	encoded, err := json.Marshal(s)
	if err != nil || len(encoded) > diagnostics.MaxSnapshotBytes {
		return false
	}
	return true
}
