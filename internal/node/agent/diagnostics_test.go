package agent

import (
	"context"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
	"testing"
)

func TestDiagnosticsJournalAckAndDisabledSnapshot(t *testing.T) {
	old := diagnostics.Enabled.Swap(true)
	defer diagnostics.Enabled.Store(old)
	j, e := openTrafficJournal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	a := &Agent{bootID: "boot", portMgr: NewPortManager(), traffic: j}
	if e = j.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: 123}}); e != nil {
		t.Fatal(e)
	}
	s := a.collectDiagnosticSnapshot(context.Background())
	if !s.Enabled || s.Traffic.PendingBytes != 123 || s.Traffic.PendingSequence != 1 || s.Process.Goroutines <= 0 {
		t.Fatal(s)
	}
	if e = j.acknowledge(protocol.TrafficAckPayload{Stream: j.stream(), Sequence: 1}); e != nil {
		t.Fatal(e)
	}
	s = a.collectDiagnosticSnapshot(context.Background())
	if s.Traffic.PendingBytes != 0 || s.Traffic.AckCount != 1 {
		t.Fatal(s.Traffic)
	}
	diagnostics.Enabled.Store(false)
	s = a.collectDiagnosticSnapshot(context.Background())
	if s.Enabled || len(s.Rules) != 0 || len(s.Pools) != 0 || s.Process.Goroutines != 0 {
		t.Fatal("disabled snapshot still collects")
	}
}
