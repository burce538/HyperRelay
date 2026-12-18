package agent

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"hyperrelay/pkg/tunnel"
)

const weightedBackendCooldown = 5 * time.Second

type weightedTunnelBackend struct {
	addr        string
	weight      int
	transport   tunnel.Transport
	failedUntil atomic.Int64 // UnixNano
}

type weightedTunnelTransport struct {
	backends     []*weightedTunnelBackend
	slots        []int
	streamCursor atomic.Uint64
	packetCursor atomic.Uint64
	cooldown     time.Duration
	now          func() time.Time
}

func newWeightedTunnelTransport(backends []*weightedTunnelBackend) *weightedTunnelTransport {
	return &weightedTunnelTransport{
		backends: backends,
		slots:    buildSmoothWeightSlots(backends),
		cooldown: weightedBackendCooldown,
		now:      time.Now,
	}
}

// buildSmoothWeightSlots 使用平滑加权轮询生成长度为 sum(weight) 的交错槽位表，
// 在严格保持权重比例的同时避免同一出口连续突刺。
func buildSmoothWeightSlots(backends []*weightedTunnelBackend) []int {
	if len(backends) == 0 {
		return nil
	}
	weights := make([]int, len(backends))
	total := 0
	for i, b := range backends {
		w := b.weight
		if w < 1 {
			w = 1
		}
		if w > 10 {
			w = 10
		}
		weights[i] = w
		total += w
	}
	current := make([]int, len(backends))
	slots := make([]int, 0, total)
	for step := 0; step < total; step++ {
		best := 0
		for i := range backends {
			current[i] += weights[i]
			if current[i] > current[best] {
				best = i
			}
		}
		current[best] -= total
		slots = append(slots, best)
	}
	return slots
}

func (w *weightedTunnelTransport) candidateOrder(cursor *atomic.Uint64) []int {
	n := len(w.backends)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return []int{0}
	}
	idx := int((cursor.Add(1) - 1) % uint64(len(w.slots)))
	primary := w.slots[idx]
	nowNS := w.now().UnixNano()

	healthy := make([]int, 0, n)
	cooled := make([]int, 0, n)
	for offset := 0; offset < n; offset++ {
		i := (primary + offset) % n
		if w.backends[i].failedUntil.Load() > nowNS {
			cooled = append(cooled, i)
		} else {
			healthy = append(healthy, i)
		}
	}
	return append(healthy, cooled...)
}

func (w *weightedTunnelTransport) markFailed(i int) {
	if w.cooldown > 0 {
		w.backends[i].failedUntil.Store(w.now().Add(w.cooldown).UnixNano())
	}
}

func (w *weightedTunnelTransport) markHealthy(i int) {
	w.backends[i].failedUntil.Store(0)
}

func (w *weightedTunnelTransport) OpenStreamContext(ctx context.Context, host string, port int) (net.Conn, error) {
	order := w.candidateOrder(&w.streamCursor)
	if len(order) == 0 {
		return nil, fmt.Errorf("no outbound tunnel backends available")
	}
	var lastErr error
	for _, i := range order {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		conn, err := w.backends[i].transport.OpenStreamContext(ctx, host, port)
		if err == nil {
			w.markHealthy(i)
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		w.markFailed(i)
	}
	return nil, lastErr
}

func (w *weightedTunnelTransport) OpenPacketChannelContext(ctx context.Context, host string, port int) (tunnel.PacketChannel, error) {
	order := w.candidateOrder(&w.packetCursor)
	if len(order) == 0 {
		return nil, fmt.Errorf("no outbound tunnel backends available")
	}
	var lastErr error
	for _, i := range order {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ch, err := w.backends[i].transport.OpenPacketChannelContext(ctx, host, port)
		if err == nil {
			w.markHealthy(i)
			return ch, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		w.markFailed(i)
	}
	return nil, lastErr
}
