package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"

	"github.com/gorilla/websocket"
)

func newFakeConnectedNode(id uint, token string, maint protocol.NodeMaintenance, bootID string) *ConnectedNode {
	return &ConnectedNode{
		ID:          id,
		Token:       token,
		Name:        fmt.Sprintf("node-%d", id),
		Online:      true,
		BootID:      bootID,
		Conn:        &websocket.Conn{},
		SendChan:    make(chan []byte, 32),
		Maintenance: maint,
		done:        make(chan struct{}),
	}
}

func TestMaintenance_CreateAndServeTerminalLifecycle(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	orig := GlobalNodeManager.nodes
	GlobalNodeManager.nodes = make(map[string]*ConnectedNode)
	GlobalNodeManager.terminals = nil
	t.Cleanup(func() {
		GlobalNodeManager.mu.Lock()
		GlobalNodeManager.nodes = orig
		GlobalNodeManager.mu.Unlock()
		GlobalNodeManager.maintenanceMu.Lock()
		GlobalNodeManager.terminals = nil
		GlobalNodeManager.maintenanceMu.Unlock()
	})

	// Disabled terminal capability
	noTerm := newFakeConnectedNode(101, "tok-noterm", protocol.NodeMaintenance{Terminal: false}, "boot-1")
	GlobalNodeManager.nodes[noTerm.Token] = noTerm
	if _, err := GlobalNodeManager.CreateTerminal(ctx, noTerm.Token, 1, 1); err == nil {
		t.Fatal("expected disabled terminal rejection")
	}

	// Valid terminal ticket creation + duplicate node conflict + 30s expiration pruning + 16 cap
	termNode := newFakeConnectedNode(102, "tok-term", protocol.NodeMaintenance{Terminal: true}, "boot-2")
	GlobalNodeManager.nodes[termNode.Token] = termNode

	id, err := GlobalNodeManager.CreateTerminal(ctx, termNode.Token, 1, 10)
	if err != nil || len(id) == 0 {
		t.Fatalf("CreateTerminal failed: %v", err)
	}
	if _, err := GlobalNodeManager.CreateTerminal(ctx, termNode.Token, 1, 10); err == nil {
		t.Fatal("expected duplicate active node ticket rejection")
	}

	// Simulate expired unattached ticket -> pruned on next CreateTerminal
	GlobalNodeManager.maintenanceMu.Lock()
	GlobalNodeManager.terminals[id].expires = time.Now().Add(-time.Second)
	GlobalNodeManager.maintenanceMu.Unlock()
	id2, err := GlobalNodeManager.CreateTerminal(ctx, termNode.Token, 1, 10)
	if err != nil || id2 == id {
		t.Fatalf("expected expired ticket replaced, err=%v id2=%q", err, id2)
	}

	// Fill 15 more active unattached tickets to hit max=16 cap
	for i := 0; i < 15; i++ {
		n := newFakeConnectedNode(uint(200+i), fmt.Sprintf("tok-cap-%d", i), protocol.NodeMaintenance{Terminal: true}, "b")
		GlobalNodeManager.nodes[n.Token] = n
		if _, err := GlobalNodeManager.CreateTerminal(ctx, n.Token, 1, 10); err != nil {
			t.Fatalf("CreateTerminal slot %d failed: %v", i, err)
		}
	}
	extra := newFakeConnectedNode(299, "tok-cap-over", protocol.NodeMaintenance{Terminal: true}, "b")
	GlobalNodeManager.nodes[extra.Token] = extra
	if _, err := GlobalNodeManager.CreateTerminal(ctx, extra.Token, 1, 10); err == nil {
		t.Fatal("expected 17th terminal ticket to be rejected")
	}

	// ServeTerminal rejects non-upgrade / cross-origin requests cleanly
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/node/terminal_ws/"+id2, nil)
	req.Host = "panel.example.com"
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	GlobalNodeManager.ServeTerminal(rec, req, id2, 1, model.UserSession{ID: 10})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad origin/upgrade, got %d", rec.Code)
	}
}

func TestMaintenance_QueueNodeUpdatesBatchPruneAndRestart(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	htmlDir := t.TempDir()
	dlDir := filepath.Join(htmlDir, "download")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binBytes := []byte("new-signed-node-binary-content")
	sum := sha256.Sum256(binBytes)
	newSHA := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(dlDir, "node_linux_amd64"), binBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "node_linux_amd64.sig"), []byte("sig"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := GlobalNodeManager.nodes
	GlobalNodeManager.nodes = make(map[string]*ConnectedNode)
	GlobalNodeManager.updates = nil
	t.Cleanup(func() {
		GlobalNodeManager.mu.Lock()
		GlobalNodeManager.nodes = orig
		GlobalNodeManager.mu.Unlock()
		GlobalNodeManager.maintenanceMu.Lock()
		GlobalNodeManager.updates = nil
		GlobalNodeManager.maintenanceMu.Unlock()
	})

	// Batch validation: 0 and 17 handles rejected
	if _, err := GlobalNodeManager.QueueNodeUpdates(ctx, htmlDir, 1, nil); err == nil {
		t.Fatal("expected empty handles rejected")
	}
	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("h-%d", i)
	}
	if _, err := GlobalNodeManager.QueueNodeUpdates(ctx, htmlDir, 1, tooMany); err == nil {
		t.Fatal("expected >16 handles rejected")
	}

	// Already running same build rejected; disabled update rejected
	oldSHA := strings.Repeat("a", 64)
	sameNode := newFakeConnectedNode(10, "tok-same", protocol.NodeMaintenance{Update: true, Arch: "amd64", Build: newSHA}, "b1")
	noUpd := newFakeConnectedNode(11, "tok-noup", protocol.NodeMaintenance{Update: false}, "b2")
	ready := newFakeConnectedNode(12, "tok-ready", protocol.NodeMaintenance{Update: true, Arch: "amd64", Build: oldSHA}, "boot-old")
	GlobalNodeManager.nodes[sameNode.Token] = sameNode
	GlobalNodeManager.nodes[noUpd.Token] = noUpd
	GlobalNodeManager.nodes[ready.Token] = ready

	if _, err := GlobalNodeManager.QueueNodeUpdates(ctx, htmlDir, 1, []string{sameNode.Token}); err == nil {
		t.Fatal("expected same-build node rejected")
	}
	if _, err := GlobalNodeManager.QueueNodeUpdates(ctx, htmlDir, 1, []string{noUpd.Token}); err == nil {
		t.Fatal("expected non-update node rejected")
	}

	// Queue succeeds, delivers update request, duplicate active update rejected
	jobs, err := GlobalNodeManager.QueueNodeUpdates(ctx, htmlDir, 1, []string{ready.Token, ready.Token})
	if err != nil || len(jobs) != 1 || jobs[0].State != "queued" || jobs[0].SHA256 != newSHA {
		t.Fatalf("QueueNodeUpdates unexpected result: jobs=%+v err=%v", jobs, err)
	}
	if _, err := GlobalNodeManager.QueueNodeUpdates(ctx, htmlDir, 1, []string{ready.Token}); err == nil {
		t.Fatal("expected active update conflict")
	}

	// Restarting report -> reconnect with new bootID + new build transitions job to succeeded
	GlobalNodeManager.acceptUpdateReport(ready, protocol.NodeUpdateReport{ID: jobs[0].ID, State: "restarting"})
	st, ok := GlobalNodeManager.GetNodeUpdate(jobs[0].ID, 1)
	if !ok || st.State != "restarting" {
		t.Fatalf("expected restarting state, got ok=%v st=%+v", ok, st)
	}
	restarted := newFakeConnectedNode(12, ready.Token, protocol.NodeMaintenance{Update: true, Arch: "amd64", Build: newSHA}, "boot-new")
	GlobalNodeManager.observeUpdateRestart(restarted)
	st, ok = GlobalNodeManager.GetNodeUpdate(jobs[0].ID, 1)
	if !ok || st.State != "succeeded" {
		t.Fatalf("expected succeeded after restart, got ok=%v st=%+v", ok, st)
	}

	// Verify 3m timeout failure & 30m removal via pruneUpdates
	GlobalNodeManager.maintenanceMu.Lock()
	GlobalNodeManager.updates["job-timeout"] = &nodeUpdateJob{
		NodeUpdateStatus: NodeUpdateStatus{ID: "job-timeout", NodeID: 99, State: "queued"},
		created:          time.Now().Add(-4 * time.Minute),
	}
	GlobalNodeManager.updates["job-old"] = &nodeUpdateJob{
		NodeUpdateStatus: NodeUpdateStatus{ID: "job-old", NodeID: 98, State: "succeeded"},
		created:          time.Now().Add(-31 * time.Minute),
	}
	GlobalNodeManager.pruneUpdates(time.Now())
	timedOut := GlobalNodeManager.updates["job-timeout"]
	_, oldStillPresent := GlobalNodeManager.updates["job-old"]
	GlobalNodeManager.maintenanceMu.Unlock()
	if timedOut == nil || timedOut.State != "failed" || oldStillPresent {
		t.Fatalf("pruneUpdates unexpected: timedOut=%+v oldStillPresent=%v", timedOut, oldStillPresent)
	}
}
