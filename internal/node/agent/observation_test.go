package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
)

func TestRF08BlockedSamplerDoesNotAccumulateOrBlockReader(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &Agent{bootID: "observation-test"}
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	collect := func(context.Context) (protocol.SystemMetrics, *diagnostics.Snapshot) {
		calls.Add(1)
		close(entered)
		<-release
		return protocol.SystemMetrics{}, diagnostics.NewSnapshot(a.bootID)
	}
	for i := 0; i < 32; i++ {
		a.observation.start(ctx, time.Millisecond, collect)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	// Simulate a long stalled call without spending ten seconds in the fixture.
	started := time.Now().Add(-11 * time.Second)
	a.observation.inFlight.Store(&started)
	begin := time.Now()
	for i := 0; i < 1000; i++ {
		s := a.diagnosticSnapshot()
		if s.Collection.Available || !s.Collection.InFlight || !s.Collection.OverBudget || !s.Collection.Stale || s.SampledAtMS != 0 {
			t.Fatal("blocked sampler reported fresh data", s.Collection)
		}
	}
	if time.Since(begin) > 300*time.Millisecond || calls.Load() != 1 {
		t.Fatal("readers blocked or extra workers created")
	}
	cancel()
	unblock()
	select {
	case <-a.observation.done:
	case <-time.After(time.Second):
		t.Fatal("worker did not exit after backend returned")
	}
	if a.observation.latest.Load() != nil {
		t.Fatal("canceled worker published a late frame")
	}
}

func TestRF08CachedSnapshotKeepsSampleTimeAndSuppressesDisabledDetails(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	a := &Agent{bootID: "boot"}
	s := diagnostics.NewSnapshot("boot")
	s.Process.Goroutines = 99
	s.Collection = &diagnostics.CollectionStats{Missing: []string{"traffic"}, RulesTruncated: true}
	a.observation.latest.Store(&observationFrame{snapshot: s, started: time.Now().Add(-11 * time.Second), duration: 3 * time.Millisecond, sequence: 7})
	got := a.diagnosticSnapshot()
	if got.SampledAtMS != s.SampledAtMS || !got.Collection.Stale || got.Collection.Sequence != 7 || !got.Collection.RulesTruncated || !slices.Contains(got.Collection.Missing, "traffic") {
		t.Fatal(got)
	}
	got.SampledAtMS = 1
	if s.SampledAtMS == 1 || s.Collection.Sequence != 0 {
		t.Fatal("reader mutated published root")
	}
	diagnostics.Enabled.Store(false)
	got = a.diagnosticSnapshot()
	if got.Enabled || got.Process.Goroutines != 0 || len(got.Collection.Missing) != 0 {
		t.Fatal("cached detail leaked while disabled")
	}
}

func TestRF08SamplingSkipsBusyOwnersAndBoundsRuleReferences(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	j, e := openTrafficJournal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	pm := NewPortManager()
	a := &Agent{bootID: "busy", portMgr: pm, traffic: j}
	pm.mu.Lock()
	j.mu.Lock()
	a.outboundMu.Lock()
	done := make(chan *diagnostics.Snapshot, 1)
	go func() { done <- a.collectDiagnosticSnapshot(context.Background()) }()
	var s *diagnostics.Snapshot
	select {
	case s = <-done:
	case <-time.After(time.Second):
		a.outboundMu.Unlock()
		j.mu.Unlock()
		pm.mu.Unlock()
		t.Fatal("sampling waited for business/journal locks")
	}
	a.outboundMu.Unlock()
	j.mu.Unlock()
	pm.mu.Unlock()
	for _, key := range []string{"rules", "traffic", "outbound_reclaim"} {
		if !slices.Contains(s.Collection.Missing, key) {
			t.Fatal("missing section disguised as zero", key)
		}
	}
	for i := uint(1); i <= 10000; i++ {
		pm.rules[i] = &RunningRule{item: protocol.RuleItem{ID: i}, instance: uint64(i)}
	}
	pm.retiring[10001] = &RunningRule{item: protocol.RuleItem{ID: 10001}, instance: 10001}
	rules, total, ok := pm.diagnosticRulesContext(context.Background())
	if !ok || len(rules) != 256 || total != 10001 {
		t.Fatal("unbounded/incorrect sample", len(rules), total, ok)
	}
	if !slices.ContainsFunc(rules, func(r diagnostics.RuleStats) bool { return r.Instance == 10001 }) {
		t.Fatal("retiring owner omitted before active sample")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s = a.collectDiagnosticSnapshot(ctx)
	if !slices.Contains(s.Collection.Missing, "details_budget") {
		t.Fatal("expired sample budget ignored")
	}
}

func TestRF08RealHeartbeatContinuesWhileSamplerStalls(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	heartbeat := make(chan protocol.HeartbeatPayload, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer conn.Close()
		var auth protocol.Message
		if conn.ReadJSON(&auth) != nil {
			return
		}
		if conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuthResp, Payload: protocol.AuthRespPayload{Success: true, TrafficVersion: 1}}) != nil {
			return
		}
		for {
			var m struct {
				Type    protocol.MsgType `json:"type"`
				Payload json.RawMessage  `json:"payload"`
			}
			if conn.ReadJSON(&m) != nil {
				return
			}
			if m.Type == protocol.MsgTypeHeartbeat {
				var h protocol.HeartbeatPayload
				if json.Unmarshal(m.Payload, &h) == nil {
					select {
					case heartbeat <- h:
					default:
					}
				}
			}
		}
	}))
	defer server.Close()
	a := NewAgent(NodeConfig{StateDir: t.TempDir(), MasterURL: server.URL, Token: "fixture", TrustPrivateNetwork: true})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); a.Stop() }()
	a.observation.start(a.ctx, time.Second, func(context.Context) (protocol.SystemMetrics, *diagnostics.Snapshot) {
		<-release
		return protocol.SystemMetrics{}, diagnostics.NewSnapshot(a.bootID)
	})
	started := make(chan struct{})
	go func() { a.Start(); close(started) }()
	select {
	case h := <-heartbeat:
		if h.Diagnostics == nil || h.Diagnostics.Collection == nil || !h.Diagnostics.Collection.InFlight || h.Diagnostics.Collection.Available {
			t.Fatal("stalled collector not distinguished", h.Diagnostics)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("sampler blocked actual heartbeat")
	}
	// Stop must not wait on the deliberately non-cancelable observation backend.
	stopped := make(chan struct{})
	go func() { a.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		unblock()
		t.Fatal("shutdown joined stalled observation")
	}
	unblock()
	select {
	case <-a.observation.done:
	case <-time.After(time.Second):
		t.Fatal("observation not reclaimed")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("agent did not stop")
	}
}
