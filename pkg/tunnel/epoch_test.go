package tunnel

import "testing"

func TestSharedPoolGenerationFollowsOutboundProcess(t *testing.T) {
	mgr := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	first, releaseFirst, err := mgr.AcquireClient("http", "127.0.0.1:1", 1, "boot-1")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()
	same, releaseSame, err := mgr.AcquireClient("http", "127.0.0.1:1", 1, "boot-1")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSame()
	next, releaseNext, err := mgr.AcquireClient("http", "127.0.0.1:1", 1, "boot-2")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseNext()
	if first != same || first == next {
		t.Fatal("control reconnect/process restart did not select the correct pool generation")
	}
	releaseFirst()
	releaseSame()
	if !first.(*MultiSessionPool).closed.Load() || next.(*MultiSessionPool).closed.Load() {
		t.Fatal("retiring old process changed the replacement pool")
	}
}
