//go:build linux

// Isolated diagnostic handle-lifetime probe. Never links production handlers.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v3/process"
)

func descriptors() map[string]int {
	files, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		panic(err)
	}
	out := map[string]int{"fd_count": len(files), "pidfd": 0}
	for _, file := range files {
		name, err := os.Readlink(filepath.Join("/proc/self/fd", file.Name()))
		if err == nil && strings.Contains(name, "anon_inode:[pidfd]") {
			out["pidfd"]++
		}
	}
	return out
}

func measure(p *process.Process) {
	if _, err := p.MemoryInfo(); err != nil {
		panic(err)
	}
	if _, err := p.Times(); err != nil {
		panic(err)
	}
}

func collect() {
	runtime.GC()
	time.Sleep(300 * time.Millisecond)
	runtime.GC()
	time.Sleep(300 * time.Millisecond)
}

func main() {
	runtime.GOMAXPROCS(1)
	prior := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(prior)
	const count = 256
	collect()
	before := descriptors()
	for i := 0; i < count; i++ {
		p, err := process.NewProcess(int32(os.Getpid()))
		if err != nil {
			panic(err)
		}
		measure(p)
	}
	perSample := descriptors()
	collect()
	afterGC := descriptors()
	p, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		panic(err)
	}
	for i := 0; i < count; i++ {
		measure(p)
	}
	cached := descriptors()
	runtime.KeepAlive(p)
	collect()
	final := descriptors()
	out := map[string]any{"calls": count, "go_version": runtime.Version(), "before": before, "per_sample_new_process": perSample, "after_gc": afterGC, "single_process_object": cached, "final": final,
		"scope": "Only this short-lived probe disables automatic GC and invokes GC to reveal handle lifetime. Production Node GC/settings unchanged; this is not a production memory benchmark."}
	b, err := json.Marshal(out)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(b))
}
