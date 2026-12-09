package forwarder

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand"
	"net"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
	"sync/atomic"
	"time"
)

// LoadBalancer 多目标地址负载均衡器
type LoadBalancer struct {
	policy         string
	targets        []string
	activeConns    []int64
	tcpFailedUntil []int64
	udpFailedUntil []int64
	counter        uint64
}

// NewLoadBalancer 创建负载均衡器
func NewLoadBalancer(policy string, targets []string) *LoadBalancer {
	if policy == "" {
		policy = "random"
	}
	cleanTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		if t != "" {
			cleanTargets = append(cleanTargets, NormalizeAddr(t))
		}
	}
	return &LoadBalancer{
		policy:         policy,
		targets:        cleanTargets,
		activeConns:    make([]int64, len(cleanTargets)),
		tcpFailedUntil: make([]int64, len(cleanTargets)),
		udpFailedUntil: make([]int64, len(cleanTargets)),
	}
}

// NormalizeAddr 统一标准化目标地址格式，支持 IPv4, IPv6 [2001::]:80, 域名
func NormalizeAddr(raw string) string {
	host, port, err := net.SplitHostPort(raw)
	if err == nil {
		return net.JoinHostPort(host, port)
	}
	// 如果没有带端口，默认给 80
	return net.JoinHostPort(raw, "80")
}

// SelectTarget 根据策略选取目标地址及对应下标
func (lb *LoadBalancer) SelectTarget(clientRemoteAddr net.Addr) (string, int) {
	if lb == nil || len(lb.targets) == 0 {
		return "", -1
	}
	if len(lb.targets) == 1 {
		return lb.targets[0], 0
	}

	switch lb.policy {
	case "round":
		idx := int((atomic.AddUint64(&lb.counter, 1) - 1) % uint64(len(lb.targets)))
		return lb.targets[idx], idx
	case "least_load":
		minIdx := 0
		minLoad := atomic.LoadInt64(&lb.activeConns[0])
		for i := 1; i < len(lb.targets); i++ {
			load := atomic.LoadInt64(&lb.activeConns[i])
			if load < minLoad {
				minLoad = load
				minIdx = i
			}
		}
		return lb.targets[minIdx], minIdx
	case "ip_hash":
		clientIP := "127.0.0.1"
		if clientRemoteAddr != nil {
			if tcpAddr, ok := clientRemoteAddr.(*net.TCPAddr); ok {
				clientIP = tcpAddr.IP.String()
			} else if udp, ok := clientRemoteAddr.(*net.UDPAddr); ok {
				clientIP = udp.IP.String()
			} else if ip, _, err := net.SplitHostPort(clientRemoteAddr.String()); err == nil {
				clientIP = ip
			} else {
				clientIP = clientRemoteAddr.String()
			}
		}
		h := fnv.New32a()
		h.Write([]byte(clientIP))
		idx := int(h.Sum32() % uint32(len(lb.targets)))
		return lb.targets[idx], idx
	case "random":
		fallthrough
	default:
		idx := rand.Intn(len(lb.targets))
		return lb.targets[idx], idx
	}
}

type lbTrackedConn struct {
	net.Conn
	onClose func()
	closed  atomic.Bool
}

func (c *lbTrackedConn) CloseWrite() error { return relay.CloseWrite(c.Conn) }
func (c *lbTrackedConn) BorrowIO() (net.Conn, func(), error) {
	conn, release, err := relay.BorrowIO(c.Conn)
	if err != nil {
		return nil, nil, err
	}
	return &relay.WorkerIO{Conn: conn, Owner: c}, release, nil
}

func (c *lbTrackedConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		if c.onClose != nil {
			c.onClose()
		}
	}
	return c.Conn.Close()
}

// DialWithFailover 支持多目标负载均衡与故障转移拨号
func (lb *LoadBalancer) DialWithFailover(ctx context.Context, dialer DialFunc, clientAddr net.Addr) (net.Conn, string, error) {
	return lb.dialNetwork(ctx, dialer, clientAddr, "tcp")
}
func (lb *LoadBalancer) DialUDPWithFailover(ctx context.Context, dialer DialFunc, clientAddr net.Addr) (net.Conn, string, error) {
	return lb.dialNetwork(ctx, dialer, clientAddr, "udp")
}
func (lb *LoadBalancer) dialNetwork(ctx context.Context, dialer DialFunc, clientAddr net.Addr, network string) (net.Conn, string, error) {
	if lb == nil || len(lb.targets) == 0 {
		return nil, "", fmt.Errorf("无可用目标地址")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	dialOne := func(attemptCtx context.Context, addr string, idx int) (net.Conn, error) {
		conn, err := resource.PendingDial(attemptCtx, addr, func() (net.Conn, error) {
			if dialer != nil {
				return dialer(attemptCtx, network, addr)
			}
			var d net.Dialer
			return d.DialContext(attemptCtx, network, addr)
		})
		if err != nil {
			return nil, err
		}
		if idx >= 0 && idx < len(lb.activeConns) {
			atomic.AddInt64(&lb.activeConns[idx], 1)
			return &lbTrackedConn{
				Conn: conn,
				onClose: func() {
					atomic.AddInt64(&lb.activeConns[idx], -1)
				},
			}, nil
		}
		return conn, nil
	}

	_, first := lb.SelectTarget(clientAddr)
	if lb.policy == "failover" {
		first = 0
	}
	order := make([]int, 0, len(lb.targets))
	order = append(order, first)
	for i := range lb.targets {
		if i != first {
			order = append(order, i)
		}
	}
	var lastErr error
	for pass := 0; pass < 2; pass++ {
		attempted := false
		for _, index := range order {
			if pass == 0 {
				if network == "udp" && time.Now().UnixNano() < atomic.LoadInt64(&lb.udpFailedUntil[index]) {
					continue
				}
				if network == "tcp" && time.Now().UnixNano() < atomic.LoadInt64(&lb.tcpFailedUntil[index]) {
					continue
				}
			}
			attempted = true
			attemptCtx := ctx
			var cancel context.CancelFunc
			if network == "tcp" && len(order) > 1 {
				attemptCtx, cancel = context.WithTimeout(ctx, 4*time.Second)
			}
			conn, err := dialOne(attemptCtx, lb.targets[index], index)
			if cancel != nil {
				cancel()
			}
			if err == nil {
				return conn, lb.targets[index], nil
			}
			lastErr = err
			// Local pressure/cancellation says nothing about backend health.
			var classified interface{ TargetFailure() bool }
			if resource.IsAdmissionRejected(err) || ctx.Err() != nil || (errors.As(err, &classified) && !classified.TargetFailure()) {
				return nil, lb.targets[index], err
			}
			if network == "udp" {
				lb.UDPFailed(lb.targets[index])
			} else if network == "tcp" {
				lb.TCPFailed(lb.targets[index])
			}
		}
		if attempted {
			break
		}
	}
	return nil, "", fmt.Errorf("all candidate targets failed: %w", lastErr)
}

func (lb *LoadBalancer) TCPFailed(target string) {
	if lb == nil {
		return
	}
	for i, addr := range lb.targets {
		if addr == target {
			atomic.StoreInt64(&lb.tcpFailedUntil[i], time.Now().Add(5*time.Second).UnixNano())
			return
		}
	}
}

func (lb *LoadBalancer) UDPFailed(target string) {
	if lb == nil {
		return
	}
	for i, addr := range lb.targets {
		if addr == target {
			atomic.StoreInt64(&lb.udpFailedUntil[i], time.Now().Add(5*time.Second).UnixNano())
			return
		}
	}
}

func (lb *LoadBalancer) Targets() []string {
	if lb == nil {
		return nil
	}
	return lb.targets
}

func (lb *LoadBalancer) Policy() string {
	if lb == nil {
		return ""
	}
	return lb.policy
}
