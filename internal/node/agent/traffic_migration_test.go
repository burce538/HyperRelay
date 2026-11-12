package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hyperrelay/pkg/protocol"
)

func migrationSeed(t *testing.T, dir string) trafficJournalState {
	t.Helper()
	j, e := openTrafficJournal(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e := j.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: 100}}); e != nil {
		t.Fatal(e)
	}
	if e := j.checkpoint([]protocol.TrafficStatItem{{RuleID: 2, Bytes: 23}}); e != nil {
		t.Fatal(e)
	}
	state := j.state
	if e := j.close(); e != nil {
		t.Fatal(e)
	}
	return state
}

func TestRF07MigrationPreservesPendingFencesSourceAndCanReturn(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "old"), filepath.Join(root, "new")
	original := migrationSeed(t, from)
	if _, e := MigrateTrafficState(from, to); e != nil {
		t.Fatal(e)
	}
	if j, e := openTrafficJournal(from); e == nil {
		j.close()
		t.Fatal("old source remained usable")
	}
	j, e := openTrafficJournal(to)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(original, j.state) {
		t.Fatal("migration changed pending/backlog identity")
	}
	j.close()
	if _, e := MigrateTrafficState(from, to); e != nil {
		t.Fatal("completed migration retry not idempotent", e)
	}
	if _, e := MigrateTrafficState(to, from); e != nil {
		t.Fatal("controlled reverse migration failed", e)
	}
	j, e = openTrafficJournal(from)
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	if !reflect.DeepEqual(original, j.state) {
		t.Fatal("return migration lost pending")
	}
}

func TestRF07MigrationRejectsActiveWriterMergeAndAliases(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	migrationSeed(t, from)
	j, e := openTrafficJournal(from)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := MigrateTrafficState(from, to); e == nil {
		t.Fatal("active writer migrated")
	}
	j.close()
	migrationSeed(t, to)
	before, _ := os.ReadFile(filepath.Join(to, "traffic.json"))
	if _, e := MigrateTrafficState(from, to); e == nil {
		t.Fatal("nonempty destination merged")
	}
	after, _ := os.ReadFile(filepath.Join(to, "traffic.json"))
	if string(before) != string(after) {
		t.Fatal("rejected merge modified destination")
	}
	if _, e := MigrateTrafficState(from, filepath.Join(from, "child")); e == nil {
		t.Fatal("nested destination accepted")
	}
	if _, e := MigrateTrafficState("relative", to); e == nil {
		t.Fatal("relative directory accepted")
	}
}

func TestRF07MigrationCrashChild(t *testing.T) {
	stage := os.Getenv("RF07_MIGRATION_CRASH_STAGE")
	if stage == "" {
		t.Skip("subprocess fault fixture")
	}
	_, e := migrateTrafficState(os.Getenv("RF07_MIGRATION_FROM"), os.Getenv("RF07_MIGRATION_TO"), func(s string) error {
		if s == stage {
			os.Exit(23)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	t.Fatal("fault point not reached")
}
func TestRF07MigrationActualProcessExitRecovery(t *testing.T) {
	for _, stage := range []string{"prepared", "source_fenced", "published"} {
		t.Run(stage, func(t *testing.T) {
			root := t.TempDir()
			from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
			original := migrationSeed(t, from)
			c := exec.Command(os.Args[0], "-test.run=^TestRF07MigrationCrashChild$", "-test.timeout=10s")
			c.Env = append(os.Environ(), "RF07_MIGRATION_CRASH_STAGE="+stage, "RF07_MIGRATION_FROM="+from, "RF07_MIGRATION_TO="+to)
			e := c.Run()
			exit, ok := e.(*exec.ExitError)
			if !ok || exit.ExitCode() != 23 {
				t.Fatal("controlled process exit missing", e)
			}
			if _, e := MigrateTrafficState(from, to); e != nil {
				t.Fatal("interrupted migration did not recover", e)
			}
			j, e := openTrafficJournal(to)
			if e != nil {
				t.Fatal(e)
			}
			defer j.close()
			if !reflect.DeepEqual(original, j.state) {
				t.Fatal("crash recovery changed ledger")
			}
		})
	}
}

func TestRF07OwnerBindingRejectsOtherGroupMasterAndStaleState(t *testing.T) {
	j, e := openTrafficJournal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	a := protocol.AuthRespPayload{TrafficVersion: 2, TrafficOwner: strings.Repeat("a", 32), NodeID: 10}
	if e := j.bindOwner(a, "http://127.0.0.1:18888"); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*protocol.AuthRespPayload){func(a *protocol.AuthRespPayload) { a.NodeID++ }, func(a *protocol.AuthRespPayload) { a.TrafficOwner = strings.Repeat("b", 32) }, func(a *protocol.AuthRespPayload) { a.TrafficAppliedThrough = 1 }} {
		bad := a
		change(&bad)
		if e := j.bindOwner(bad, "http://127.0.0.1:18888"); e == nil || j.allowNewTraffic() {
			t.Fatal("incompatible owner/stale journal admitted")
		}
	}
	if e := j.bindOwner(a, "https://127.0.0.1:18888"); e != nil || !j.allowNewTraffic() {
		t.Fatal("same durable Master identity could not change URL", e)
	}
	legacy := a
	legacy.TrafficVersion = 1
	if e := j.bindOwner(legacy, "https://127.0.0.1:18888"); e != nil {
		t.Fatal("previous Master profile cannot take over", e)
	}
	if e := j.bindOwner(legacy, "http://other.example"); e == nil {
		t.Fatal("legacy profile silently changed owner origin")
	}
}

func TestRF07MigrationOwnerSidecarAndRecoveryChecksum(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	migrationSeed(t, from)
	owner, _ := json.Marshal(trafficOwner{Version: 1, Master: strings.Repeat("a", 32), Node: 10, Origin: "origin"})
	if e := writeLedgerFile(filepath.Join(from, "traffic.owner.json"), owner); e != nil {
		t.Fatal(e)
	}
	_, e := migrateTrafficState(from, to, func(stage string) error {
		if stage == "source_fenced" {
			return os.ErrClosed
		}
		return nil
	})
	if e == nil {
		t.Fatal("interruption missing")
	}
	data, e := os.ReadFile(filepath.Join(to, "traffic.transfer.data"))
	if e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(to, "traffic.transfer.data"), []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := MigrateTrafficState(from, to); e == nil {
		t.Fatal("corrupt recovery copy accepted")
	}
	if e := os.WriteFile(filepath.Join(to, "traffic.transfer.data"), data, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := MigrateTrafficState(from, to); e != nil {
		t.Fatal(e)
	}
	copied, _ := os.ReadFile(filepath.Join(to, "traffic.owner.json"))
	if string(copied) != string(owner) {
		t.Fatal("owner sidecar lost")
	}
}

func TestRF07PreviousJournalImplementationTakesOverPending(t *testing.T) {
	legacy := os.Getenv("HYPERRELAY_RF07_LEGACY_READER")
	if legacy == "" {
		t.Skip("requires exact previous-release Linux reader")
	}
	if !strings.HasPrefix(legacy, "/opt/hyperrelay/review-tests/RF07/") && !strings.HasPrefix(legacy, "/opt/nyanpass/review-tests/RF07/") {
		t.Fatal("unowned legacy test binary")
	}
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	migrationSeed(t, from)
	if _, e := MigrateTrafficState(from, to); e != nil {
		t.Fatal(e)
	}
	for _, fixture := range []struct{ dir, mode string }{{from, "fenced"}, {to, "takeover"}} {
		c := exec.Command(legacy, "-test.run=^TestRF07LegacyProbe$", "-test.v", "-test.timeout=10s")
		c.Env = append(os.Environ(), "RF07_LEGACY_DIR="+fixture.dir, "RF07_LEGACY_MODE="+fixture.mode)
		if out, e := c.CombinedOutput(); e != nil {
			t.Fatalf("previous journal takeover failed: %v %s", e, out)
		}
	}
	j, e := openTrafficJournal(to)
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	p := j.pending()
	if p == nil || p.Sequence != 2 || p.Stats[0].Bytes != 23 {
		t.Fatal("new version could not continue previous writer")
	}
}
