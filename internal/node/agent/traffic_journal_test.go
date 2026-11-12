package agent

import (
	"hyperrelay/pkg/protocol"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTrafficJournalRetryACKLossAndRestart(t *testing.T) {
	directory := t.TempDir()
	journal, e := openTrafficJournal(directory)
	if e != nil {
		t.Fatal(e)
	}
	if e = journal.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: 100}}); e != nil {
		t.Fatal(e)
	}
	first := journal.pending()
	if other, e := openTrafficJournal(directory); e == nil {
		other.close()
		t.Fatal("second writer acquired active state directory")
	}
	if first == nil || first.Sequence != 1 || first.Stats[0].Bytes != 100 {
		t.Fatal(first)
	}
	// Failed sends and dropped ACKs do not mutate the persisted pending batch.
	journal.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: 200}})
	journal.close()
	restarted, e := openTrafficJournal(directory)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.close()
	if next := restarted.pending(); next.Sequence != 1 || next.Stream != first.Stream || next.Stats[0].Bytes != 100 {
		t.Fatal("pending identity changed", next)
	}
	restarted.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: 99})
	if restarted.pending() == nil {
		t.Fatal("wrong ACK cleared pending")
	}
	if e = restarted.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: 1}); e != nil {
		t.Fatal(e)
	}
	restarted.checkpoint(nil)
	second := restarted.pending()
	if second.Sequence != 2 || second.Stats[0].Bytes != 200 {
		t.Fatal(second)
	}
	restarted.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: 1})
	if restarted.pending() == nil {
		t.Fatal("delayed ACK cleared newer batch")
	}
}

func TestTrafficStateDirectoryWithoutServiceHOME(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	if runtime.GOOS == "windows" {
		return
	}
	directory, e := trafficDirectory(NodeConfig{Token: "test"})
	if e != nil || !filepath.IsAbs(directory) {
		t.Fatal(directory, e)
	}
	if os.Geteuid() == 0 && filepath.Dir(directory) != "/var/lib/hyperrelay/state" {
		t.Fatal("system service did not use persistent system directory", directory)
	}
}

func TestTrafficJournalDiskFailureRestoresDeltaAndPending(t *testing.T) {
	directory := t.TempDir()
	journal, e := openTrafficJournal(directory)
	if e != nil {
		t.Fatal(e)
	}
	a := NewAgent(NodeConfig{StateDir: t.TempDir()})
	a.traffic.close()
	a.traffic = journal
	defer a.Stop()
	journal.path = filepath.Join(directory, "missing", "traffic.json")
	a.portMgr.addTraffic(1, 123)
	a.checkpointTraffic()
	if journal.pending() != nil || journal.state.Sequence != 0 {
		t.Fatal("failed checkpoint mutated state")
	}
	journal.path = filepath.Join(directory, "traffic.json")
	a.checkpointTraffic()
	first := journal.pending()
	if first == nil || first.Stats[0].Bytes != 123 {
		t.Fatal("failed checkpoint lost delta", first)
	}
	journal.path = filepath.Join(directory, "missing", "traffic.json")
	if e = journal.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: first.Sequence}); e == nil || journal.pending() == nil {
		t.Fatal("failed ACK persistence discarded pending")
	}
}

func TestTrafficJournalRejectsCorruptionAndGracefulStopCheckpoints(t *testing.T) {
	directory := t.TempDir()
	if e := os.WriteFile(filepath.Join(directory, "traffic.json"), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := openTrafficJournal(directory); e == nil {
		t.Fatal("corrupt journal replaced silently")
	}
	config := NodeConfig{StateDir: t.TempDir()}
	a := NewAgent(config)
	a.portMgr.addTraffic(42, 300)
	a.Stop()
	path, e := trafficDirectory(config)
	if e != nil {
		t.Fatal(e)
	}
	j, e := openTrafficJournal(path)
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	if j.pending() == nil || j.pending().Stats[0].Bytes != 300 {
		t.Fatal("graceful stop lost final counter")
	}
}
