// Linux-only bounded lab generator. No credentials and no production imports.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type config struct {
	Role    string `json:"role"`
	Kind    string `json:"kind"`
	Host    string `json:"host"`
	Ports   []int  `json:"ports"`
	Nonce   string `json:"nonce"`
	Flows   int    `json:"flows"`
	PPS     int    `json:"pps"`
	Size    int    `json:"size"`
	Seconds int    `json:"seconds"`
	Ramp    int    `json:"ramp_per_second"`
}
type counters struct{ sent, received, errors, corrupt, duplicate, opened, closed, active, peak atomic.Int64 }
type histogram struct {
	bins [1002]uint64
	n    uint64
	max  float64
}

func (h *histogram) add(ms float64) {
	i := int(ms)
	if i > 1001 {
		i = 1001
	}
	if i < 0 {
		i = 0
	}
	h.bins[i]++
	h.n++
	if ms > h.max {
		h.max = ms
	}
}
func (h *histogram) merge(x *histogram) {
	for i, v := range x.bins {
		h.bins[i] += v
	}
	h.n += x.n
	if x.max > h.max {
		h.max = x.max
	}
}
func (h *histogram) quantile(p float64) any {
	if h.n == 0 {
		return nil
	}
	want := uint64(float64(h.n-1)*p) + 1
	var n uint64
	for i, v := range h.bins {
		n += v
		if n >= want {
			if i == 1001 {
				return 5000.0
			}
			return float64(i + 1)
		}
	}
	return nil
}
func atomicJSON(file string, v any) {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	tmp := file + ".tmp"
	if e = os.WriteFile(tmp, b, 0600); e != nil {
		panic(e)
	}
	if e = os.Rename(tmp, file); e != nil {
		panic(e)
	}
}
func snapshot(c *counters) map[string]any {
	return map[string]any{"sent": c.sent.Load(), "received": c.received.Load(), "socket_errors": c.errors.Load(), "corrupt": c.corrupt.Load(), "duplicate": c.duplicate.Load(), "opened": c.opened.Load(), "closed": c.closed.Load(), "active": c.active.Load(), "peak_active": c.peak.Load()}
}
func incActive(c *counters) {
	n := c.active.Add(1)
	for {
		p := c.peak.Load()
		if n <= p || c.peak.CompareAndSwap(p, n) {
			return
		}
	}
}
func server(ctx context.Context, cfg config, c *counters, nonce []byte) {
	lc := net.ListenConfig{Control: func(network, address string, raw syscall.RawConn) error {
		var inner error
		e := raw.Control(func(fd uintptr) { inner = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, 15, 1) })
		if e != nil {
			return e
		}
		return inner
	}}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		p, e := lc.ListenPacket(ctx, "udp4", fmt.Sprintf(":%d", cfg.Ports[0]))
		if e != nil {
			panic(e)
		}
		u := p.(*net.UDPConn)
		if e = u.SetReadBuffer(4 << 20); e != nil {
			panic(e)
		}
		if e = u.SetWriteBuffer(4 << 20); e != nil {
			panic(e)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer u.Close()
			b := make([]byte, 65535)
			for {
				u.SetReadDeadline(time.Now().Add(time.Second))
				n, a, e := u.ReadFromUDP(b)
				if e != nil {
					if ctx.Err() != nil {
						return
					}
					if x, ok := e.(net.Error); ok && x.Timeout() {
						continue
					}
					c.errors.Add(1)
					continue
				}
				if n < 32 || !bytes.Equal(b[:16], nonce) {
					c.corrupt.Add(1)
					continue
				}
				c.received.Add(1)
				if _, e = u.WriteToUDP(b[:n], a); e != nil {
					c.errors.Add(1)
				} else {
					c.sent.Add(1)
				}
			}
		}()
	}
	l, e := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.Ports[1]))
	if e != nil {
		panic(e)
	}
	go func() { <-ctx.Done(); l.Close() }()
	for {
		conn, e := l.Accept()
		if e != nil {
			break
		}
		c.opened.Add(1)
		incActive(c)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer conn.Close()
			defer c.active.Add(-1)
			defer c.closed.Add(1)
			b := make([]byte, 64)
			for {
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				_, e := io.ReadFull(conn, b)
				if e != nil {
					if e != io.EOF && ctx.Err() == nil {
						c.errors.Add(1)
					}
					return
				}
				if !bytes.Equal(b[:16], nonce) {
					c.corrupt.Add(1)
					return
				}
				c.received.Add(1)
				if _, e = conn.Write(b); e != nil {
					c.errors.Add(1)
					return
				}
				c.sent.Add(1)
				if ctx.Err() != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
}
func udp(cfg config, c *counters, nonce []byte, start time.Time) histogram {
	var wg sync.WaitGroup
	out := make(chan histogram, cfg.Flows)
	end := start.Add(time.Duration(cfg.Seconds) * time.Second)
	for flow := 0; flow < cfg.Flows; flow++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var hist histogram
			a, e := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", cfg.Host, cfg.Ports[id%len(cfg.Ports)]))
			if e != nil {
				panic(e)
			}
			u, e := net.DialUDP("udp4", nil, a)
			if e != nil {
				c.errors.Add(1)
				out <- hist
				return
			}
			defer u.Close()
			u.SetReadBuffer(4 << 20)
			u.SetWriteBuffer(4 << 20)
			maxseq := cfg.Seconds*cfg.PPS/cfg.Flows + cfg.Seconds + 512
			seen := make([]bool, maxseq)
			done := make(chan histogram, 1)
			go func() {
				var h histogram
				b := make([]byte, 65535)
				u.SetReadDeadline(end.Add(3 * time.Second))
				for {
					n, e := u.Read(b)
					if e != nil {
						if x, ok := e.(net.Error); !ok || !x.Timeout() {
							c.errors.Add(1)
						}
						break
					}
					if n != cfg.Size || !bytes.Equal(b[:16], nonce) || int(binary.BigEndian.Uint32(b[16:20])) != id {
						c.corrupt.Add(1)
						continue
					}
					seq := int(binary.BigEndian.Uint32(b[20:24]))
					valid := seq < len(seen)
					for j := 32; j < n && valid; j++ {
						if b[j] != byte(j%251) {
							valid = false
						}
					}
					if !valid {
						c.corrupt.Add(1)
						continue
					}
					if seen[seq] {
						c.duplicate.Add(1)
						continue
					}
					seen[seq] = true
					sent := int64(binary.BigEndian.Uint64(b[24:32]))
					ms := float64(time.Since(start).Nanoseconds()-sent) / 1e6
					if ms < 0 {
						c.corrupt.Add(1)
						continue
					}
					if h.n == 0 {
						c.opened.Add(1) // Distinct source sockets with an authenticated echo.
					}
					c.received.Add(1)
					h.add(ms)
				}
				done <- h
			}()
			b := make([]byte, cfg.Size)
			copy(b, nonce)
			binary.BigEndian.PutUint32(b[16:20], uint32(id))
			for i := 32; i < len(b); i++ {
				b[i] = byte(i % 251)
			}
			interval := time.Second * time.Duration(cfg.Flows) / time.Duration(cfg.PPS)
			seq := 0
			for time.Now().Before(end) {
				next := start.Add(time.Duration(id)*time.Second/time.Duration(cfg.PPS) + time.Duration(seq)*interval)
				if d := time.Until(next); d > 0 {
					time.Sleep(d)
					continue
				}
				if seq >= maxseq {
					panic("sequence budget")
				}
				binary.BigEndian.PutUint32(b[20:24], uint32(seq))
				binary.BigEndian.PutUint64(b[24:32], uint64(time.Since(start).Nanoseconds()))
				u.SetWriteDeadline(end)
				if _, e := u.Write(b); e != nil {
					c.errors.Add(1)
				} else {
					c.sent.Add(1)
				}
				seq++
			}
			hist = <-done
			out <- hist
		}(flow)
	}
	wg.Wait()
	close(out)
	var combined histogram
	for h := range out {
		combined.merge(&h)
	}
	return combined
}
func tcp(cfg config, c *counters, nonce []byte, start time.Time) histogram {
	var wg sync.WaitGroup
	out := make(chan histogram, cfg.Flows)
	holdStart := start.Add(time.Duration(float64(cfg.Flows) / float64(cfg.Ramp) * float64(time.Second)))
	end := holdStart.Add(time.Duration(cfg.Seconds) * time.Second)
	for id := 0; id < cfg.Flows; id++ {
		next := start.Add(time.Duration(float64(id) / float64(cfg.Ramp) * float64(time.Second)))
		if d := time.Until(next); d > 0 {
			time.Sleep(d)
		}
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var h histogram
			defer func() { out <- h }()
			conn, e := net.DialTimeout("tcp4", fmt.Sprintf("%s:%d", cfg.Host, cfg.Ports[id%len(cfg.Ports)]), 3*time.Second)
			if e != nil {
				c.errors.Add(1)
				return
			}
			defer conn.Close()
			c.opened.Add(1)
			incActive(c)
			defer c.active.Add(-1)
			defer c.closed.Add(1)
			b := make([]byte, 64)
			copy(b, nonce)
			binary.BigEndian.PutUint32(b[16:20], uint32(id))
			reply := make([]byte, 64)
			seq := 0
			for time.Now().Before(end) {
				binary.BigEndian.PutUint32(b[20:24], uint32(seq))
				t := time.Now()
				conn.SetDeadline(t.Add(3 * time.Second))
				if _, e = conn.Write(b); e != nil {
					c.errors.Add(1)
					return
				}
				c.sent.Add(1)
				if _, e = io.ReadFull(conn, reply); e != nil {
					c.errors.Add(1)
					return
				}
				if !bytes.Equal(b, reply) {
					c.corrupt.Add(1)
					return
				}
				c.received.Add(1)
				if !time.Now().Before(holdStart) {
					h.add(float64(time.Since(t).Nanoseconds()) / 1e6)
				}
				seq++
				next := t.Add(time.Second)
				if d := time.Until(next); d > 0 {
					time.Sleep(d)
				}
			}
		}(id)
	}
	wg.Wait()
	close(out)
	var combined histogram
	for h := range out {
		combined.merge(&h)
	}
	return combined
}
func main() {
	if len(os.Args) != 2 {
		panic("expected owned config path")
	}
	p, e := filepath.Abs(os.Args[1])
	if e != nil {
		panic(e)
	}
	var cfg config
	b, e := os.ReadFile(p)
	if e != nil {
		panic(e)
	}
	if e = json.Unmarshal(b, &cfg); e != nil {
		panic(e)
	}
	nonce, e := hex.DecodeString(cfg.Nonce)
	if e != nil || len(nonce) != 16 {
		panic("nonce")
	}
	if cfg.Seconds < 5 || cfg.Seconds > 7200 || len(cfg.Ports) == 0 {
		panic("duration/ports")
	}
	for _, port := range cfg.Ports {
		if port < 19181 || port > 53539 {
			panic("port outside fixture range")
		}
	}
	c := new(counters)
	var holdMin atomic.Int64
	holdMin.Store(int64(cfg.Flows))
	var holdSamples atomic.Int64
	start := time.Now()
	done := make(chan struct{})
	folder := filepath.Dir(p)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				elapsed := time.Since(start).Seconds()
				if cfg.Role != "server" && cfg.Kind == "tcp" && elapsed >= float64(cfg.Flows)/float64(cfg.Ramp)+1 && elapsed < float64(cfg.Flows)/float64(cfg.Ramp)+float64(cfg.Seconds)-1 {
					n := c.active.Load()
					if n < holdMin.Load() {
						holdMin.Store(n)
					}
					holdSamples.Add(1)
				}
				v := snapshot(c)
				v["elapsed_seconds"] = time.Since(start).Seconds()
				v["goroutines"] = runtime.NumGoroutine()
				atomicJSON(filepath.Join(folder, "progress.json"), v)
			}
		}
	}()
	var h histogram
	if cfg.Role == "server" {
		if len(cfg.Ports) != 2 {
			panic("server ports")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Seconds)*time.Second)
		defer cancel()
		server(ctx, cfg, c, nonce)
	} else {
		if cfg.Flows < 1 || cfg.Flows > 10000 || cfg.Seconds > 120 || cfg.Size < 32 || cfg.Size > 1400 || cfg.Ramp < 1 || cfg.Ramp > 1000 || cfg.PPS < 1 || cfg.PPS > 500000 {
			panic("load bounds")
		}
		switch cfg.Kind {
		case "udp":
			h = udp(cfg, c, nonce, start)
		case "tcp":
			h = tcp(cfg, c, nonce, start)
		default:
			panic("kind")
		}
	}
	close(done)
	v := snapshot(c)
	v["config"] = cfg
	v["elapsed_seconds"] = time.Since(start).Seconds()
	v["send_seconds"] = cfg.Seconds
	v["hold_min_active"] = holdMin.Load()
	v["hold_samples"] = holdSamples.Load()
	v["rtt_ms"] = map[string]any{"samples": h.n, "p50_upper": h.quantile(.5), "p95_upper": h.quantile(.95), "p99_upper": h.quantile(.99), "max": h.max, "histogram_resolution_ms": 1, "overflow_bucket_upper_ms": 5000}
	v["actual_send_pps"] = float64(c.sent.Load()) / float64(cfg.Seconds)
	v["not_echoed"] = c.sent.Load() - c.received.Load()
	atomicJSON(filepath.Join(folder, "result.json"), v)
	j, _ := json.Marshal(v)
	fmt.Println(string(j))
}
