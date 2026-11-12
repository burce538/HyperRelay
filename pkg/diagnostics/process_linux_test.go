//go:build linux

package diagnostics

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func selfPIDFDCount(t *testing.T) int {
	t.Helper()
	files, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, file := range files {
		name, err := os.Readlink(filepath.Join("/proc/self/fd", file.Name()))
		if err == nil && strings.Contains(name, "anon_inode:[pidfd]") {
			count++
		}
	}
	return count
}

func TestProcessSnapshotsDoNotAccumulatePIDFDs(t *testing.T) {
	Process()
	runtime.GC()
	prior := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(prior)
	before := selfPIDFDCount(t)
	for i := 0; i < 256; i++ {
		s := Process()
		if !s.RSSAvailable || !s.CPUAvailable || s.RSSBytes == 0 || s.Goroutines < 1 {
			t.Fatalf("incomplete process snapshot: %+v", s)
		}
	}
	if growth := selfPIDFDCount(t) - before; growth > 2 {
		t.Fatalf("256 snapshots retained %d additional pidfds without GC", growth)
	}
}
