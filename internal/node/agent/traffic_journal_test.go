package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hyperrelay/pkg/protocol"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestGroupTrafficDirectoryIndependentOfTokenAndAdoptsLegacyDir(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	origin := "https://panel.example.com:18888"

	dir1, err := groupTrafficDirectory(NodeConfig{MasterURL: origin, Token: "old-token-111"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	dir2, err := groupTrafficDirectory(NodeConfig{MasterURL: origin + "/", Token: "new-token-222"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if dir1 != dir2 {
		t.Fatalf("group traffic dir changed across token rotation: %q vs %q", dir1, dir2)
	}
	dirOther, err := groupTrafficDirectory(NodeConfig{MasterURL: origin, Token: "new-token-222"}, 8)
	if err != nil {
		t.Fatal(err)
	}
	if dirOther == dir1 {
		t.Fatal("distinct device groups shared one directory")
	}

	// Seed a legacy token-hashed directory under the same base and verify automatic adoption.
	parent := filepath.Dir(dir1)
	legacyDir := filepath.Join(parent, strings.Repeat("a", 32))
	j, err := openTrafficJournal(legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.checkpoint([]protocol.TrafficStatItem{{RuleID: 5, Bytes: 4096}}); err != nil {
		t.Fatal(err)
	}
	expectedStream := j.stream()
	_ = j.close()

	originSum := sha256.Sum256([]byte(origin))
	ownerBytes, _ := json.Marshal(trafficOwner{
		Version: 1,
		Master:  strings.Repeat("b", 32),
		Node:    7,
		Origin:  hex.EncodeToString(originSum[:]),
	})
	if err := writeLedgerFile(filepath.Join(legacyDir, "traffic.owner.json"), ownerBytes); err != nil {
		t.Fatal(err)
	}

	adoptLegacyGroupDirectory(parent, origin, 7, dir1)
	adopted, err := openTrafficJournal(dir1)
	if err != nil {
		t.Fatal(err)
	}
	defer adopted.close()
	if adopted.stream() != expectedStream || adopted.pending() == nil || adopted.pending().Stats[0].Bytes != 4096 {
		t.Fatalf("adopted journal lost stream or pending state: stream=%q pending=%+v", adopted.stream(), adopted.pending())
	}
}

func TestResolveOutboundListenPort(t *testing.T) {
	cases := map[string]int{
		"":                28888,
		"61.15.36.73":     28888,
		"61.15.36.73:900": 900,
		"[::1]:29123":     29123,
		"example.com":     28888,
	}
	for host, want := range cases {
		if got := resolveOutboundListenPort(host); got != want {
			t.Fatalf("resolveOutboundListenPort(%q) = %d, want %d", host, got, want)
		}
	}
}
