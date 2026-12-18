package agent

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"

	"hyperrelay/pkg/forwarder"
)

const (
	protectedDestCacheTTL       = 30 * time.Second
	protectedDestStaleGraceTTL  = 10 * time.Minute
	protectedDestErrorRetryWait = 5 * time.Second
)

// protectedDestCache caches master DNS resolution and local interface addresses
// so high-CPS forwarding does not fire an uncached DNS query and netlink
// enumeration on every single dial, while preserving fail-closed SSRF safety.
type protectedDestCache struct {
	mu           sync.Mutex
	host         string
	cached       forwarder.ProtectedDestinations
	cachedAt     time.Time
	nextRefresh  time.Time
	hasCached    bool
	inflight     chan struct{}
	lastErr      error
	lastErrAt    time.Time
	// Optional hooks for deterministic unit tests (nil in production).
	nowFn     func() time.Time
	lookupFn  func(context.Context, string) ([]netip.Addr, error)
	ifAddrsFn func() ([]net.Addr, error)
}

func (c *protectedDestCache) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *protectedDestCache) resolve(ctx context.Context, masterHost string) (forwarder.ProtectedDestinations, error) {
	if err := ctx.Err(); err != nil {
		return forwarder.ProtectedDestinations{}, err
	}
	for {
		now := c.now()
		c.mu.Lock()
		if c.hasCached && c.host == masterHost && now.Before(c.nextRefresh) {
			res := c.cached
			c.mu.Unlock()
			return res, nil
		}
		if c.inflight != nil {
			wait := c.inflight
			c.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return forwarder.ProtectedDestinations{}, ctx.Err()
			}
		}
		// Start one shared refresh for this host.
		done := make(chan struct{})
		c.inflight = done
		c.mu.Unlock()

		// Use a decoupled bounded timeout so one caller cancelling early cannot
		// abort the shared refresh for all other concurrent dials.
		refreshCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		fresh, err := c.fetch(refreshCtx, masterHost)
		cancel()

		finishAt := c.now()
		c.mu.Lock()
		c.inflight = nil
		if err == nil {
			c.host = masterHost
			c.cached = fresh
			c.cachedAt = finishAt
			c.nextRefresh = finishAt.Add(protectedDestCacheTTL)
			c.hasCached = true
			c.lastErr = nil
			c.mu.Unlock()
			close(done)
			return fresh, nil
		}
		c.lastErr = err
		c.lastErrAt = finishAt
		// On transient DNS/netlink error, serve recent cached master/local set
		// during the bounded grace window so a brief resolver hiccup does not
		// drop new IP-targeted connections. Cold start and expired grace fail closed.
		if c.hasCached && c.host == masterHost && finishAt.Sub(c.cachedAt) < protectedDestStaleGraceTTL {
			c.nextRefresh = finishAt.Add(protectedDestErrorRetryWait)
			stale := c.cached
			c.mu.Unlock()
			close(done)
			return stale, nil
		}
		c.mu.Unlock()
		close(done)
		return forwarder.ProtectedDestinations{}, err
	}
}

func (c *protectedDestCache) fetch(ctx context.Context, masterHost string) (forwarder.ProtectedDestinations, error) {
	var set forwarder.ProtectedDestinations
	if masterHost != "" {
		if ip, err := netip.ParseAddr(masterHost); err == nil {
			set.Master = []netip.Addr{ip}
		} else {
			lookup := c.lookupFn
			if lookup == nil {
				lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
					return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
				}
			}
			ips, err := lookup(ctx, masterHost)
			if err != nil {
				return forwarder.ProtectedDestinations{}, err
			}
			set.Master = ips
		}
	}
	ifAddrs := c.ifAddrsFn
	if ifAddrs == nil {
		ifAddrs = net.InterfaceAddrs
	}
	local, err := ifAddrs()
	if err != nil {
		return forwarder.ProtectedDestinations{}, err
	}
	set.Local = make([]netip.Addr, 0, len(local))
	for _, address := range local {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil {
			set.Local = append(set.Local, prefix.Addr())
		}
	}
	return set, nil
}

func (pm *PortManager) protectedDestinationSet(ctx context.Context) (forwarder.ProtectedDestinations, error) {
	return pm.protectedCache.resolve(ctx, pm.masterHost)
}

func (pm *PortManager) protectedDestinations(ctx context.Context) ([]netip.Addr, error) {
	set, err := pm.protectedDestinationSet(ctx)
	if err != nil {
		return nil, err
	}
	combined := make([]netip.Addr, 0, len(set.Master)+len(set.Local))
	combined = append(combined, set.Master...)
	combined = append(combined, set.Local...)
	return combined, nil
}

func (pm *PortManager) guardDestination(dial forwarder.DialFunc) forwarder.DialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		protected, err := pm.protectedDestinationSet(ctx)
		if err != nil {
			return nil, err
		}
		return pm.destinationPolicy.DialProtected(ctx, network, address, protected, dial)
	}
}
