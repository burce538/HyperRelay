package agent

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProtectedDestinationCacheCoalescesAndRefreshes(t *testing.T) {
	pm := NewPortManager()
	pm.masterHost = "panel.example.test"

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var dnsCalls atomic.Int32
	var ifaceCalls atomic.Int32
	gate := make(chan struct{})
	var dnsErr atomic.Pointer[error]
	var masterIP atomic.Pointer[netip.Addr]
	ip1 := netip.MustParseAddr("198.51.100.10")
	masterIP.Store(&ip1)

	pm.protectedCache.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	pm.protectedCache.lookupFn = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if dnsCalls.Add(1) == 1 {
			<-gate
		}
		if ep := dnsErr.Load(); ep != nil && *ep != nil {
			return nil, *ep
		}
		return []netip.Addr{*masterIP.Load()}, nil
	}
	pm.protectedCache.ifAddrsFn = func() ([]net.Addr, error) {
		ifaceCalls.Add(1)
		return []net.Addr{&net.IPNet{IP: net.IPv4(192, 0, 2, 5), Mask: net.CIDRMask(24, 32)}}, nil
	}

	// 1. 32 concurrent cold calls coalesce into a single DNS lookup + single InterfaceAddrs call.
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			set, err := pm.protectedDestinationSet(context.Background())
			if err != nil {
				errs <- err
				return
			}
			if len(set.Master) != 1 || set.Master[0] != ip1 {
				errs <- errors.New("unexpected master ip")
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := dnsCalls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced DNS lookup, got %d", got)
	}
	if got := ifaceCalls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced InterfaceAddrs call, got %d", got)
	}

	// 2. Subsequent calls within TTL hit cache with zero DNS/netlink calls.
	advance(protectedDestCacheTTL - time.Second)
	if _, err := pm.protectedDestinationSet(context.Background()); err != nil {
		t.Fatal(err)
	}
	if dnsCalls.Load() != 1 || ifaceCalls.Load() != 1 {
		t.Fatalf("expected cache hit within TTL, got dns=%d iface=%d", dnsCalls.Load(), ifaceCalls.Load())
	}

	// 3. Transient DNS failure after TTL serves stale master IP and backs off retries.
	tmpErr := errors.New("dns server timeout")
	dnsErr.Store(&tmpErr)
	advance(2 * time.Second)
	set, err := pm.protectedDestinationSet(context.Background())
	if err != nil {
		t.Fatalf("expected stale fallback on transient DNS error, got: %v", err)
	}
	if len(set.Master) != 1 || set.Master[0] != ip1 {
		t.Fatalf("unexpected stale master set: %+v", set.Master)
	}
	if dnsCalls.Load() != 2 {
		t.Fatalf("expected 2nd DNS attempt after TTL, got %d", dnsCalls.Load())
	}
	// Immediate follow-up stays inside error backoff window (no DNS storm).
	if _, err := pm.protectedDestinationSet(context.Background()); err != nil {
		t.Fatal(err)
	}
	if dnsCalls.Load() != 2 {
		t.Fatalf("expected backoff to suppress immediate retry, got dns=%d", dnsCalls.Load())
	}

	// 4. Recovery after backoff updates cached IP.
	var nilErr error
	dnsErr.Store(&nilErr)
	ip2 := netip.MustParseAddr("198.51.100.20")
	masterIP.Store(&ip2)
	advance(protectedDestErrorRetryWait + time.Second)
	set, err = pm.protectedDestinationSet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Master) != 1 || set.Master[0] != ip2 {
		t.Fatalf("expected refreshed master IP %v, got %+v", ip2, set.Master)
	}

	// 5. After stale grace window expires, DNS failure fails closed.
	dnsErr.Store(&tmpErr)
	advance(protectedDestStaleGraceTTL + time.Minute)
	if _, err := pm.protectedDestinationSet(context.Background()); err == nil {
		t.Fatal("expected fail-closed error once stale grace expired")
	}
}

func TestProtectedDestinationCacheColdStartFailsClosed(t *testing.T) {
	pm := NewPortManager()
	pm.masterHost = "broken.example.test"
	pm.protectedCache.lookupFn = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return nil, errors.New("nxdomain")
	}
	if _, err := pm.protectedDestinationSet(context.Background()); err == nil {
		t.Fatal("expected cold-start DNS error to fail closed")
	}
}
