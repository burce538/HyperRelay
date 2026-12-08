package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/probe"
	"hyperrelay/pkg/protocol"
)

const observationInterval = 3 * time.Second
const observationBudget = 200 * time.Millisecond
const observationStale = 10 * time.Second

type observationFrame struct {
	metrics  protocol.SystemMetrics
	snapshot *diagnostics.Snapshot
	started  time.Time
	duration time.Duration
	sequence uint64
}

// One process worker publishes immutable frames. No timer spawns a replacement
// when an OS/probe call stalls; readers and shutdown never join that call.
type observationSampler struct {
	once     sync.Once
	latest   atomic.Pointer[observationFrame]
	inFlight atomic.Pointer[time.Time]
	done     chan struct{}
}

func (s *observationSampler) start(ctx context.Context, interval time.Duration, collect func(context.Context) (protocol.SystemMetrics, *diagnostics.Snapshot)) {
	s.once.Do(func() {
		s.done = make(chan struct{})
		go func() {
			defer close(s.done)
			var sequence uint64
			for {
				if ctx.Err() != nil {
					return
				}
				started := time.Now()
				s.inFlight.Store(&started)
				job, cancel := context.WithTimeout(ctx, observationBudget)
				metrics, snapshot := collect(job)
				diagnostics.BoundSnapshot(snapshot)
				cancel()
				if ctx.Err() != nil {
					s.inFlight.Store(nil)
					return
				}
				sequence++
				s.latest.Store(&observationFrame{metrics: metrics, snapshot: snapshot, started: started, duration: time.Since(started), sequence: sequence})
				s.inFlight.Store(nil)
				// Delay from completion: no catch-up bursts after a slow sample.
				timer := time.NewTimer(interval)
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

func (a *Agent) startObservations() {
	a.observation.start(a.ctx, observationInterval, func(ctx context.Context) (protocol.SystemMetrics, *diagnostics.Snapshot) {
		metrics := probe.CollectMetrics()
		return metrics, a.collectDiagnosticSnapshot(ctx)
	})
}

func (a *Agent) cachedObservations() (protocol.SystemMetrics, *diagnostics.Snapshot) {
	meta := &diagnostics.CollectionStats{BudgetMS: observationBudget.Milliseconds(), IntervalMS: observationInterval.Milliseconds(), Stale: true}
	var metrics protocol.SystemMetrics
	snapshot := diagnostics.NewSnapshot(a.bootID)
	if frame := a.observation.latest.Load(); frame != nil {
		metrics = frame.metrics
		copy := *frame.snapshot
		snapshot = &copy
		meta.Sequence = frame.sequence
		meta.Available = true
		meta.AgeMS = time.Since(frame.started).Milliseconds()
		meta.DurationMS = frame.duration.Milliseconds()
		meta.DurationNS = uint64(frame.duration)
		meta.Stale = time.Since(frame.started) > observationStale
		if meta.Stale && metrics.Host != nil {
			host := *metrics.Host
			host.TCPConnCount, host.UDPConnCount = nil, nil
			metrics.Host = &host
		}
		meta.OverBudget = frame.duration > observationBudget
		if frame.snapshot.Collection != nil {
			meta.Missing = frame.snapshot.Collection.Missing
			meta.RulesTruncated = frame.snapshot.Collection.RulesTruncated
			meta.PoolsTruncated = frame.snapshot.Collection.PoolsTruncated
		}
	} else {
		snapshot.SampledAtMS = 0
	}
	if started := a.observation.inFlight.Load(); started != nil {
		meta.InFlight = true
		meta.InFlightMS = time.Since(*started).Milliseconds()
		if time.Since(*started) > observationBudget {
			meta.OverBudget = true
		}
	}
	// A switch-off immediately suppresses an earlier detailed frame, including
	// while its replacement probe is stalled. It does not touch billing state.
	if !diagnostics.Enabled.Load() {
		sampledAt := snapshot.SampledAtMS
		snapshot = diagnostics.NewSnapshot(a.bootID)
		snapshot.SampledAtMS = sampledAt
		meta.Missing = nil
	}
	snapshot.Collection = meta
	return metrics, snapshot
}

func (a *Agent) diagnosticSnapshot() *diagnostics.Snapshot { _, s := a.cachedObservations(); return s }
