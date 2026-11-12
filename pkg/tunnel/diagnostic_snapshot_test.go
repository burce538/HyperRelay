package tunnel

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestRF08PoolSnapshotSkipsManagerLockAndBoundsReferences(t *testing.T) {
	m := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	m.mu.Lock()
	done := make(chan bool, 1)
	go func() { _, _, ok := m.DiagnosticsContext(context.Background()); done <- ok }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("busy manager reported complete")
		}
	case <-time.After(time.Second):
		m.mu.Unlock()
		t.Fatal("snapshot waited on manager")
	}
	m.mu.Unlock()
	for i := 0; i < 200; i++ {
		m.clients[fmt.Sprint(i)] = &SharedClientEntry{client: &MultiSessionPool{observationID: uint64(i + 1), protocol: "http", warmDone: make(chan struct{})}, refCount: 1}
	}
	pools, total, ok := m.DiagnosticsContext(context.Background())
	if !ok || len(pools) != 128 || total != 200 {
		t.Fatal("pool detail cap lost total", len(pools), total, ok)
	}
}
