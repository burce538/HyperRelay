package agent

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"hyperrelay/pkg/protocol"
)

// Opt-in only: the original VM1 orchestrator mounts one owned 16 MiB tmpfs.
// Never fill the VM's normal state/data/root filesystem to simulate ENOSPC.
func TestRF07ActualENOSPCPreservesPendingAndRetriesExactly(t *testing.T) {
	dir := os.Getenv("HYPERRELAY_RF07_ENOSPC_FIXTURE")
	if dir == "" {
		t.Skip("requires owned original-lab tmpfs fixture")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != dir || (!strings.HasPrefix(dir, "/opt/hyperrelay/review-tests/RF07/") && !strings.HasPrefix(dir, "/opt/nyanpass/review-tests/RF07/")) || filepath.Base(dir) != "storage-fixture" {
		t.Fatal("refuse unowned fixture path")
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		t.Fatal(err)
	}
	if fs.Type != unix.TMPFS_MAGIC || uint64(fs.Blocks)*uint64(fs.Bsize) > 32<<20 {
		t.Fatal("refuse to fill a non-fixture filesystem")
	}
	a := NewAgent(NodeConfig{StateDir: dir})
	defer a.Stop()
	if a.trafficErr != nil {
		t.Fatal(a.trafficErr)
	}
	j := a.traffic
	// Isolate write-failure handling from the separate 64 MiB floor test: this
	// tiny fixture deliberately reports ample space while the real write fails.
	j.spaceProbe = func(string) (trafficSpace, error) { return trafficSpace{available: 512 << 20}, nil }
	a.portMgr.addTraffic(1, 100)
	a.checkpointTraffic()
	first := j.pending()
	before, err := os.ReadFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	filler := filepath.Join(dir, "owned-fill")
	f, err := os.OpenFile(filler, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(filler)
	block := make([]byte, 1<<20)
	var fullErr error
	for i := 0; i < 32; i++ {
		if _, fullErr = f.Write(block); fullErr != nil {
			break
		}
	}
	_ = f.Close()
	if !errors.Is(fullErr, unix.ENOSPC) {
		t.Fatal("fixture did not produce real ENOSPC", fullErr)
	}
	a.portMgr.addTraffic(1, 23)
	a.checkpointTraffic()
	if j.allowNewTraffic() || !reflect.DeepEqual(first, j.pending()) {
		t.Fatal("ENOSPC admitted work or changed pending identity")
	}
	after, err := os.ReadFile(j.path)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("failed persistence replaced durable journal", err)
	}
	if err := os.Remove(filler); err != nil {
		t.Fatal(err)
	}
	a.checkpointTraffic()
	if !j.allowNewTraffic() || j.state.Backlog[1] != 23 {
		t.Fatal("failed checkpoint delta lost or doubled")
	}
	if err := j.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: first.Sequence}); err != nil {
		t.Fatal(err)
	}
	if err := j.checkpoint(nil); err != nil {
		t.Fatal(err)
	}
	second := j.pending()
	if second == nil || second.Sequence != first.Sequence+1 || len(second.Stats) != 1 || second.Stats[0].Bytes != 23 {
		t.Fatal("recovered bytes were not exactly once")
	}
}
