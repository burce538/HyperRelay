package service

import (
	"context"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/storage"
	"testing"
	"time"
)

func TestRF08MasterCachedReadsDoNotWaitForDatabase(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	db := trafficTestDB(t)
	pool, e := db.DB()
	if e != nil {
		t.Fatal(e)
	}
	pool.SetMaxOpenConns(1)
	conn, e := pool.Conn(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if s := collectMasterTrafficDiagnostics(ctx, db); s.QueryOK {
		t.Fatal("blocked query claimed valid")
	}
	if time.Since(start) > time.Second {
		t.Fatal("SQL sampling ignored context")
	}
	f := &masterTrafficFrame{value: &MasterTrafficStats{QueryOK: true}, started: time.Now().Add(-11 * time.Second), sequence: 4}
	prior := masterSnapshots.latest.Swap(f)
	defer masterSnapshots.latest.Store(prior)
	start = time.Now()
	for i := 0; i < 1000; i++ {
		s := MasterTrafficDiagnostics()
		if !s.Available || !s.Stale || s.Sequence != 4 {
			t.Fatal(s)
		}
	}
	if time.Since(start) > 300*time.Millisecond {
		t.Fatal("API getter waited for storage")
	}
	diagnostics.Enabled.Store(false)
	if MasterTrafficDiagnostics() != nil {
		t.Fatal("disabled cached data leaked")
	}
}

func TestRF08MasterObservationNeverProbesBillingStorage(t *testing.T) {
	db := trafficTestDB(t)
	db.Statement.Settings.Store("hyperrelay:database-file", "/controlled/unused-db")
	probe := masterSpaceProbe
	calls := 0
	masterSpaceProbe = func(string) (storage.Space, error) {
		calls++
		t.Error("observation performed billing filesystem probe")
		return storage.Space{}, nil
	}
	defer func() { masterSpaceProbe = probe }()
	masterStorageCache.Lock()
	done := make(chan *MasterTrafficStats, 1)
	go func() { done <- collectMasterTrafficDiagnostics(context.Background(), db) }()
	select {
	case s := <-done:
		masterStorageCache.Unlock()
		if !s.QueryOK || s.StorageSampleAvailable || calls != 0 {
			t.Fatal(s)
		}
	case <-time.After(time.Second):
		masterStorageCache.Unlock()
		t.Fatal("observation waited for billing guard lock")
	}
}
func TestRF08DiagnosticLabelsAndBytesAreBounded(t *testing.T) {
	s := diagnostics.NewSnapshot("boot")
	s.NativeStorage = map[string]int64{"client-address": 1}
	if validDiagnostics(s, "boot") {
		t.Fatal("arbitrary native key retained")
	}
	s.NativeStorage = nil
	s.Timings = map[string]diagnostics.TimingStats{"http://credential@example": {}}
	if validDiagnostics(s, "boot") {
		t.Fatal("arbitrary timer label retained")
	}
	s.Timings = nil
	s.Pools = []diagnostics.PoolStats{{Protocol: "secret", Slots: nil}}
	if validDiagnostics(s, "boot") {
		t.Fatal("unknown protocol label retained")
	}
	s.Pools = nil
	if !validDiagnostics(s, "boot") {
		t.Fatal("old optional snapshot rejected")
	}
}
