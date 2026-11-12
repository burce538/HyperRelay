package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/diagnostics"
	"sync"
	"sync/atomic"
	"time"
)

type masterStages struct{ lock, snapshot, compile, encode, enqueue, receive, apply diagnostics.Timing }

var masterStage masterStages

func masterTimings() map[string]diagnostics.TimingStats {
	return map[string]diagnostics.TimingStats{"plan_lock_wait": masterStage.lock.Stats(), "plan_snapshot": masterStage.snapshot.Stats(), "plan_compile": masterStage.compile.Stats(), "plan_encode": masterStage.encode.Stats(), "plan_enqueue": masterStage.enqueue.Stats(), "traffic_receive": masterStage.receive.Stats(), "traffic_apply": masterStage.apply.Stats()}
}

type masterTrafficFrame struct {
	value    *MasterTrafficStats
	started  time.Time
	duration time.Duration
	sequence uint64
}
type masterObservation struct {
	once   sync.Once
	latest atomic.Pointer[masterTrafficFrame]
	busy   atomic.Pointer[time.Time]
}

var masterSnapshots masterObservation
var masterObservationBoot = func() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}()

// Explicit process startup only: API requests cannot spawn work or run SQL.
func StartMasterObservations(ctx context.Context) {
	db := model.DB
	masterSnapshots.start(ctx, func(ctx context.Context) *MasterTrafficStats { return collectMasterTrafficDiagnostics(ctx, db) })
}
func (m *masterObservation) start(ctx context.Context, collect func(context.Context) *MasterTrafficStats) {
	m.once.Do(func() {
		go func() {
			var sequence uint64
			for {
				if ctx.Err() != nil {
					return
				}
				if diagnostics.Enabled.Load() {
					start := time.Now()
					m.busy.Store(&start)
					job, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
					s := collect(job)
					cancel()
					if ctx.Err() != nil {
						m.busy.Store(nil)
						return
					}
					s.Timings = masterTimings()
					sequence++
					m.latest.Store(&masterTrafficFrame{s, start, time.Since(start), sequence})
					m.busy.Store(nil)
				}
				timer := time.NewTimer(3 * time.Second)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	})
}
func (m *masterObservation) read() *MasterTrafficStats {
	s := &MasterTrafficStats{BootID: masterObservationBoot, BudgetMS: 200, Stale: true, ReceiptSemantics: "durable_receive", StreamLimit: trafficAdmissionLimits.streams, ReceiptLimit: trafficAdmissionLimits.receipts, PendingLimit: trafficAdmissionLimits.pending}
	if f := m.latest.Load(); f != nil {
		*s = *f.value
		s.BootID = masterObservationBoot
		s.BudgetMS = 200
		s.Available = true
		s.SampledAtMS = f.started.UnixMilli()
		s.AgeMS = time.Since(f.started).Milliseconds()
		s.Stale = time.Since(f.started) > 10*time.Second
		s.DurationMS = f.duration.Milliseconds()
		s.DurationNS = uint64(f.duration)
		s.OverBudget = f.duration > 200*time.Millisecond
		s.Sequence = f.sequence
	}
	if busy := m.busy.Load(); busy != nil {
		s.InFlight = true
		s.InFlightMS = time.Since(*busy).Milliseconds()
		s.OverBudget = s.OverBudget || time.Since(*busy) > 200*time.Millisecond
	}
	return s
}
func MasterTrafficDiagnostics() *MasterTrafficStats {
	if !diagnostics.Enabled.Load() {
		return nil
	}
	return masterSnapshots.read()
}
