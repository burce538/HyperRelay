package limiter

import (
	"context"
	"net"
	"sync"
	"sync/atomic"

	"golang.org/x/time/rate"
)

// BandwidthLimiter 基于令牌桶实现的带宽速率限制器
type BandwidthLimiter struct {
	limiter  *rate.Limiter
	limitBps int64
}

// NewBandwidthLimiter uses bytes/second, matching the API/UI stored value.
func NewBandwidthLimiter(limitBytesPerSec int64) *BandwidthLimiter {
	if limitBytesPerSec <= 0 {
		return nil
	}
	burst := limitBytesPerSec / 10
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	if burst > 4*1024*1024 {
		burst = 4 * 1024 * 1024
	}
	return &BandwidthLimiter{limiter: rate.NewLimiter(rate.Limit(limitBytesPerSec), int(burst)), limitBps: limitBytesPerSec}
}
func (l *BandwidthLimiter) BurstBytes() int {
	if l == nil {
		return 0
	}
	return l.limiter.Burst()
}
func (l *BandwidthLimiter) BytesPerSecond() int64 {
	if l == nil {
		return 0
	}
	return l.limitBps
}

func (l *BandwidthLimiter) WaitN(ctx context.Context, bytes int) error {
	if l == nil || l.limiter == nil || bytes <= 0 {
		return nil
	}
	burst := l.limiter.Burst()
	if burst <= 0 {
		burst = 32 * 1024
	}
	remaining := bytes
	for remaining > 0 {
		chunk := remaining
		if chunk > burst {
			chunk = burst
		}
		if err := l.limiter.WaitN(ctx, chunk); err != nil {
			return err
		}
		remaining -= chunk
	}
	return nil
}

// ConcurrencyLimiter 并发连接数限制器
type ConcurrencyLimiter struct {
	maxConnections int64
	current        int64
	peak           atomic.Int64
	denied         atomic.Uint64
}

func NewConcurrencyLimiter(maxConn int64) *ConcurrencyLimiter {
	return &ConcurrencyLimiter{maxConnections: maxConn}
}

func (cl *ConcurrencyLimiter) Acquire() bool {
	if cl == nil {
		return true
	}
	curr := atomic.AddInt64(&cl.current, 1)
	if cl.maxConnections > 0 && curr > cl.maxConnections {
		atomic.AddInt64(&cl.current, -1)
		cl.denied.Add(1)
		return false
	}
	for p := cl.peak.Load(); curr > p && !cl.peak.CompareAndSwap(p, curr); p = cl.peak.Load() {
	}
	return true
}

func (cl *ConcurrencyLimiter) Limit() int64 {
	if cl == nil {
		return 0
	}
	return cl.maxConnections
}
func (cl *ConcurrencyLimiter) Peak() int64 {
	if cl == nil {
		return 0
	}
	return cl.peak.Load()
}
func (cl *ConcurrencyLimiter) Denied() uint64 {
	if cl == nil {
		return 0
	}
	return cl.denied.Load()
}

func (cl *ConcurrencyLimiter) Release() {
	if cl != nil {
		atomic.AddInt64(&cl.current, -1)
	}
}

// IPLimiter 客户端 IP 数独立限制器
type IPLimiter struct {
	denied atomic.Uint64
	maxIPs int
	mu     sync.Mutex
	active map[string]int // IP -> 连接数计数
}

func NewIPLimiter(maxIPs int) *IPLimiter {
	return &IPLimiter{
		maxIPs: maxIPs,
		active: make(map[string]int),
	}
}

func (il *IPLimiter) Acquire(addr net.Addr) bool {
	if il == nil || il.maxIPs <= 0 || addr == nil {
		return true
	}
	ip, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		ip = addr.String()
	}

	il.mu.Lock()
	defer il.mu.Unlock()

	if _, exists := il.active[ip]; exists {
		il.active[ip]++
		return true
	}

	if len(il.active) >= il.maxIPs {
		il.denied.Add(1)
		return false
	}

	il.active[ip] = 1
	return true
}
func (il *IPLimiter) Snapshot() (used, limit int, denied uint64, available, tracked bool) {
	if il == nil {
		return 0, 0, 0, true, false
	}
	if !il.mu.TryLock() {
		return 0, il.maxIPs, il.denied.Load(), false, il.maxIPs > 0
	}
	defer il.mu.Unlock()
	return len(il.active), il.maxIPs, il.denied.Load(), true, il.maxIPs > 0
}

func (il *IPLimiter) Release(addr net.Addr) {
	if il == nil || il.maxIPs <= 0 || addr == nil {
		return
	}
	ip, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		ip = addr.String()
	}

	il.mu.Lock()
	defer il.mu.Unlock()

	if count, exists := il.active[ip]; exists {
		if count <= 1 {
			delete(il.active, ip)
		} else {
			il.active[ip] = count - 1
		}
	}
}

func (cl *ConcurrencyLimiter) Current() int64 {
	if cl == nil {
		return 0
	}
	return atomic.LoadInt64(&cl.current)
}
