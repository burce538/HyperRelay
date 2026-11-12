package service

import (
	"context"
	"hyperrelay/pkg/diagnostics"
	"testing"
	"time"
)

func TestDiagnosticsPipelineFailureAndBounds(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	db := trafficTestDB(t)
	before := collectMasterTrafficDiagnostics(context.Background(), db)
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 10)); e != nil {
		t.Fatal(e)
	}
	db.Exec("CREATE TRIGGER diagnostic_fault BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	NewTrafficAggregator(time.Second).Flush()
	s := collectMasterTrafficDiagnostics(context.Background(), db)
	if !s.QueryOK || s.PendingBatches != 1 || s.ApplyErrors != before.ApplyErrors+1 || s.AppliedBatches != before.AppliedBatches {
		t.Fatal(before, s)
	}
	db.Exec("DROP TRIGGER diagnostic_fault")
	NewTrafficAggregator(time.Second).Flush()
	s = collectMasterTrafficDiagnostics(context.Background(), db)
	if !s.QueryOK || s.PendingBatches != 0 || s.AppliedBatches != before.AppliedBatches+1 {
		t.Fatal(s)
	}
	snapshot := diagnostics.NewSnapshot("boot")
	if !validDiagnostics(snapshot, "boot") || validDiagnostics(snapshot, "other") {
		t.Fatal("generation not checked")
	}
	snapshot.Rules = make([]diagnostics.RuleStats, 257)
	if validDiagnostics(snapshot, "boot") {
		t.Fatal("unbounded snapshot accepted")
	}
	diagnostics.Enabled.Store(false)
	if MasterTrafficDiagnostics() != nil {
		t.Fatal("disabled diagnostics performed query")
	}
}

func TestRF08CollectionMetadataIsBoundedAndLegacyOptional(t *testing.T) {
	s := diagnostics.NewSnapshot("boot")
	if !validDiagnostics(s, "boot") {
		t.Fatal("legacy snapshot rejected")
	}
	s.Collection = &diagnostics.CollectionStats{BudgetMS: 200, IntervalMS: 3000, Missing: []string{"rules", "traffic"}}
	if !validDiagnostics(s, "boot") {
		t.Fatal("bounded collection metadata rejected")
	}
	for _, bad := range []diagnostics.CollectionStats{{Missing: []string{"client-address"}}, {Missing: []string{"rules", "rules"}}, {AgeMS: -1}, {BudgetMS: 60001}, {IntervalMS: 60001}} {
		s.Collection = &bad
		if validDiagnostics(s, "boot") {
			t.Fatal("invalid metadata retained", bad)
		}
	}
}
