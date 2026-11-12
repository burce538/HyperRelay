package agent

import (
	"context"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
	"runtime"
	"testing"
	"time"
)

func TestRF08RetiredOwnerAndCloseStageRemainVisible(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	pm, item, entered, unblock := rf02BlockedRule(t)
	done := make(chan struct{})
	item.Paused = true
	go func() { pm.SyncRules([]protocol.RuleItem{item}); close(done) }()
	rf02WaitEntered(t, entered)
	a := &Agent{portMgr: pm, bootID: "retired"}
	s := a.collectDiagnosticSnapshot(context.Background())
	if s.Lifecycle == nil || !s.Lifecycle.Available || s.Lifecycle.Retiring == 0 || s.Timings["rule_close"].Active != 1 || s.Resources.Work["tcp_work"].Limit <= 0 {
		t.Fatal("detached owner/close not observable", s.Lifecycle, s.Timings)
	}
	unblock()
	<-done
	if pm.observed.close.Stats().Active != 0 || pm.observed.close.Stats().Count == 0 {
		t.Fatal("close completion not observed")
	}
}
func TestRF08SamplerCyclesReclaimWorkers(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 40; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		var s observationSampler
		s.start(ctx, time.Hour, func(context.Context) (protocol.SystemMetrics, *diagnostics.Snapshot) {
			return protocol.SystemMetrics{}, diagnostics.NewSnapshot("cycles")
		})
		deadline := time.Now().Add(time.Second)
		for s.latest.Load() == nil && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s.latest.Load() == nil {
			cancel()
			t.Fatal("sampling never published")
		}
		cancel()
		select {
		case <-s.done:
		case <-time.After(time.Second):
			t.Fatal("worker did not drain")
		}
	}
	if growth := runtime.NumGoroutine() - before; growth > 4 {
		t.Fatal("sample workers retained", growth)
	}
}
func BenchmarkRF08CachedObservationRead(b *testing.B) {
	a := &Agent{bootID: "bench"}
	a.observation.latest.Store(&observationFrame{snapshot: diagnostics.NewSnapshot("bench"), started: time.Now(), sequence: 1})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = a.cachedObservations()
	}
}
