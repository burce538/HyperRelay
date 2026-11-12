package agent

import (
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/tunnel"
	"testing"
	"time"
)

func TestZZRF05AgentNativeOwnersReleased(t *testing.T) {
	end := time.Now().Add(5 * time.Second)
	for (tunnel.NativeMemoryDiagnostics().Used != 0 || resource.ProcessProviderPhysical().Used() != 0) && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	if s := tunnel.NativeMemoryDiagnostics(); s.Used != 0 || s.Reserved != 0 || resource.ProcessProviderPhysical().Used() != 0 {
		t.Fatal("native/provider owners retained after package cleanup", s, tunnel.NativeStorageDiagnostics(), resource.ProcessProviderPhysical().Used())
	}
	t.Logf("RF05_AGENT_NATIVE_FINAL %+v classes=%+v", tunnel.NativeMemoryDiagnostics(), tunnel.NativeStorageDiagnostics())
}
