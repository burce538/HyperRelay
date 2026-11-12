package forwarder

import (
	"context"
	"testing"
	"time"
)

func TestRF08DiagnosticStatsSkipsBusyShardAndPendingLock(t *testing.T) {
	f := NewPacketEngine(PacketEngineConfig{RuleID: 1, TargetAddr: "unused:1"})
	defer f.Close()
	f.mu.Lock()
	engineDone := make(chan bool, 1)
	go func() { s, ok := f.TryStats(context.Background()); engineDone <- !ok && s.Partial }()
	select {
	case partial := <-engineDone:
		if !partial {
			f.mu.Unlock()
			t.Fatal("busy pending lock reported complete")
		}
	case <-time.After(time.Second):
		f.mu.Unlock()
		t.Fatal("diagnostic waited on pending lock")
	}
	f.mu.Unlock()
	table := &udpSessionTable{}
	table.shards[0].mu.Lock()
	done := make(chan bool, 1)
	go func() { _, _, ok := table.tryStats(context.Background()); done <- ok }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("busy shard reported complete")
		}
	case <-time.After(time.Second):
		table.shards[0].mu.Unlock()
		t.Fatal("diagnostic waited on session shard")
	}
	table.shards[0].mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, ok := table.tryStats(ctx); ok {
		t.Fatal("expired snapshot iterated table")
	}
}
