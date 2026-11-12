package agent

import (
	"errors"
	"time"

	"hyperrelay/pkg/diagnostics"
)

const (
	trafficJournalLimit  = 2 << 20
	trafficBacklogLimit  = 16384
	trafficStorageFloor  = 64 << 20
	trafficStorageResume = 128 << 20
)

type trafficSpace struct {
	available           uint64
	inodes              uint64
	hasInodes, readOnly bool
}
type trafficStorageHealth struct {
	checkedAt           time.Time
	pendingSince        time.Time
	Allowed             bool
	Reason              string
	Available           uint64
	AvailableInodes     uint64
	JournalBytes        int
	CheckedAtMS         int64
	LastDurableMS       int64
	DurabilityUncertain bool
}

// Only the checkpoint/ACK owner probes the filesystem. Business admission reads
// one immutable atomic snapshot and never waits for journal I/O or its mutex.
func (j *trafficJournal) allowNewTraffic() bool {
	if j == nil {
		return false
	}
	s := j.health.Load()
	return s != nil && s.Allowed && time.Since(s.checkedAt) <= 10*time.Second && (s.pendingSince.IsZero() || time.Since(s.pendingSince) < 90*time.Second)
}
func (j *trafficJournal) refreshStorage(size int, writeErr error) {
	probe := j.spaceProbe
	if probe == nil {
		probe = trafficFilesystemSpace
	}
	space, err := probe(j.path)
	now := time.Now()
	s := &trafficStorageHealth{checkedAt: now, pendingSince: j.pendingSince, Available: space.available, AvailableInodes: space.inodes, JournalBytes: size, CheckedAtMS: now.UnixMilli(), LastDurableMS: 0, DurabilityUncertain: j.durabilityUncertain}
	if !j.lastDurable.IsZero() {
		s.LastDurableMS = j.lastDurable.UnixMilli()
	}
	if err == nil {
		if space.available < trafficStorageFloor || (space.hasInodes && space.inodes < 128) {
			j.diskProtected = true
		}
		if space.available >= trafficStorageResume && (!space.hasInodes || space.inodes >= 256) {
			j.diskProtected = false
		}
	}
	switch {
	case j.ownerBlocked:
		s.Reason = "ledger_owner_mismatch"
	case writeErr != nil:
		s.Reason = "journal_write_failed"
		var committed journalCommitError
		if errors.As(writeErr, &committed) {
			s.Reason = "journal_commit_uncertain"
		}
	case j.writeFailed:
		s.Reason = "journal_write_failed"
	case err != nil:
		s.Reason = "storage_probe_failed"
	case space.readOnly:
		s.Reason = "storage_read_only"
	case space.available < trafficStorageFloor:
		s.Reason = "storage_free_space_low"
	case space.hasInodes && space.inodes < 128:
		s.Reason = "storage_inodes_low"
	case j.diskProtected:
		s.Reason = "storage_recovery_reserve_low"
	case size >= trafficJournalLimit*3/4:
		s.Reason = "journal_size_protection"
	case len(j.state.Backlog) >= trafficBacklogLimit*3/4:
		s.Reason = "journal_key_protection"
	default:
		s.Allowed = true
		s.Reason = "healthy"
	}
	j.health.Store(s)
}
func (j *trafficJournal) storageStats() diagnostics.TrafficStorageStats {
	if j == nil {
		return diagnostics.TrafficStorageStats{Reason: "unavailable"}
	}
	s := j.health.Load()
	if s == nil {
		return diagnostics.TrafficStorageStats{Reason: "uninitialized"}
	}
	allowed, reason := s.Allowed, s.Reason
	if allowed && !j.allowNewTraffic() {
		allowed = false
		reason = "storage_health_stale"
		if !s.pendingSince.IsZero() && time.Since(s.pendingSince) >= 90*time.Second {
			reason = "pending_ack_stalled"
		}
	}
	return diagnostics.TrafficStorageStats{AdmissionAllowed: allowed, Reason: reason, AvailableBytes: s.Available, AvailableInodes: s.AvailableInodes, JournalBytes: s.JournalBytes, CheckedAtMS: s.CheckedAtMS, LastDurableMS: s.LastDurableMS, DurabilityUncertain: s.DurabilityUncertain, MinFreeBytes: trafficStorageFloor, ResumeFreeBytes: trafficStorageResume, JournalLimitBytes: trafficJournalLimit}
}
