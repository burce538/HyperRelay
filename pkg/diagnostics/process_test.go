package diagnostics

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/shirou/gopsutil/v3/process"
)

func TestProcessRetriesFailedConstruction(t *testing.T) {
	selfProcess.Lock()
	prior, factory := selfProcess.value, createSelfProcess
	selfProcess.value = nil
	calls := 0
	createSelfProcess = func(pid int32) (*process.Process, error) {
		calls++
		if calls == 1 {
			return &process.Process{Pid: -1}, errors.New("temporary construction failure")
		}
		return process.NewProcess(pid)
	}
	selfProcess.Unlock()
	t.Cleanup(func() {
		selfProcess.Lock()
		selfProcess.value, createSelfProcess = prior, factory
		selfProcess.Unlock()
	})
	if s := Process(); s.RSSAvailable || s.CPUAvailable {
		t.Fatal("failed construction must not publish process counters")
	}
	if s := Process(); !s.RSSAvailable || !s.CPUAvailable {
		t.Fatal("failed construction was cached instead of retried")
	}
	if calls != 2 || selfProcess.value.Pid != int32(os.Getpid()) {
		t.Fatal("retry did not cache the successful self observation object")
	}
}

func TestProcessSnapshotsConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 16; j++ {
				if s := Process(); !s.RSSAvailable || !s.CPUAvailable {
					t.Errorf("incomplete concurrent snapshot: %+v", s)
					return
				}
			}
		}()
	}
	wg.Wait()
}
