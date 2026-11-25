package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"sort"
	"sync/atomic"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/relay"
)

var nextPoolID atomic.Uint64

func (p *MultiSessionPool) DiagnosticPoolID() uint64 { return p.observationID }

type slotCounters struct {
	dials, dialErrors, opens, openErrors, timeouts, readBytes, writeBytes atomic.Uint64
}

func (p *MultiSessionPool) observe(conn net.Conn, slot int) net.Conn {
	if !diagnostics.Enabled.Load() {
		return conn
	}
	s := &p.observed[slot]
	s.opens.Add(1)
	return &observedConn{Conn: conn, stats: s}
}

type observedConn struct {
	net.Conn
	stats *slotCounters
}

func (c *observedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.stats.readBytes.Add(uint64(n))
	}
	return n, err
}
func (c *observedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		c.stats.writeBytes.Add(uint64(n))
	}
	return n, err
}
func (c *observedConn) CloseWrite() error    { return relay.CloseWrite(c.Conn) }
func (c *observedConn) StreamWriteSize() int { return relay.StreamWriteSize(c.Conn) }
func (c *observedConn) CopyStreamTo(dst io.Writer, onRead func(int)) (int64, error, bool) {
	return relay.CopyStreamSource(dst, c.Conn, func(n int) {
		c.stats.readBytes.Add(uint64(n))
		if onRead != nil {
			onRead(n)
		}
	})
}
func (c *observedConn) PacketBatchMode() relay.PacketBatchMode {
	_, mode := relay.BatchWriter(c.Conn)
	return mode
}
func (c *observedConn) WritePacketBatch(p [][]byte, b []byte) (int, error) {
	w, m := relay.BatchWriter(c.Conn)
	if m == relay.PacketSerial {
		return 0, errors.ErrUnsupported
	}
	n, e := w.WritePacketBatch(p, b)
	var bytes uint64
	for _, payload := range p[:n] {
		bytes += uint64(len(payload))
	}
	c.stats.writeBytes.Add(bytes)
	return n, e
}
func (c *observedConn) BorrowIO() (net.Conn, func(), error) {
	conn, release, err := relay.BorrowIO(c.Conn)
	if err != nil {
		return nil, nil, err
	}
	return &observedConn{Conn: conn, stats: c.stats}, release, nil
}

func (p *MultiSessionPool) observeOpenError(slot int, err error) {
	if !diagnostics.Enabled.Load() {
		return
	}
	p.observed[slot].openErrors.Add(1)
	p.observeTimeout(slot, err)
}

func (p *MultiSessionPool) observeTimeout(slot int, err error) {
	if !diagnostics.Enabled.Load() {
		return
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		p.observed[slot].timeouts.Add(1)
	}
}
func (p *MultiSessionPool) diagnostics() diagnostics.PoolStats {
	result := diagnostics.PoolStats{ID: p.observationID, Protocol: p.protocol}
	if p.protocol == "quic" {
		result.QUICBackend = "go"
		if p.options.RustQUIC != nil {
			result.QUICBackend = "rust"
		}
	}
	result.Timings = map[string]diagnostics.TimingStats{"physical_dial": p.dialTiming.Stats(), "logical_open": p.openTiming.Stats()}
	if p.nativeBudget != nil {
		result.NativeMemory = p.nativeBudget.Stats()
	}
	result.UDPMode = "stream"
	if p.protocol == "quic" && !p.options.ForceUDPStream {
		result.UDPMode = "auto"
	}
	result.Prewarm = !p.options.DisablePrewarm
	select {
	case <-p.warmDone:
		result.WarmupFinished = true
	default:
	}
	for i := range p.observed {
		c := &p.observed[i]
		s := diagnostics.SlotStats{Slot: i, State: "busy", Dials: c.dials.Load(), DialErrors: c.dialErrors.Load(), Opens: c.opens.Load(), OpenErrors: c.openErrors.Load(), Timeouts: c.timeouts.Load(), ReadBytes: c.readBytes.Load(), WriteBytes: c.writeBytes.Load()}
		select {
		case p.sessionMus[i].gate <- struct{}{}:
			s.State = "empty"
			if session := p.sessions[i]; session != nil {
				s.State = "closed"
				if !session.IsClosed() {
					s.State, s.Connected = "connected", true
					if sess, ok := session.(*SmuxSessionWrapper); ok {
						s.SmuxVersion = sess.version
					}
				}
			}
			p.sessionMus[i].Unlock()
		default:
		}
		if p.closed.Load() {
			s.State = "closing"
			s.Connected = false
			s.SmuxVersion = 0
		}
		result.Slots = append(result.Slots, s)
	}
	return result
}

// Never export the cache key: it contains address and identity material.
func (m *SharedManager) Diagnostics() ([]diagnostics.PoolStats, int) {
	p, total, _ := m.diagnosticsContext(context.Background(), true)
	return p, total
}
func (m *SharedManager) DiagnosticsContext(ctx context.Context) ([]diagnostics.PoolStats, int, bool) {
	return m.diagnosticsContext(ctx, false)
}
func (m *SharedManager) OwnerCounts() (active, retiring int, ok bool) {
	if !m.mu.TryLock() {
		return 0, 0, false
	}
	defer m.mu.Unlock()
	return len(m.clients), len(m.retiring), true
}

func (m *SharedManager) diagnosticsContext(ctx context.Context, wait bool) ([]diagnostics.PoolStats, int, bool) {
	if wait {
		m.mu.Lock()
	} else if !m.mu.TryLock() {
		return nil, 0, false
	}
	var pools []diagnostics.PoolStats
	type ref struct {
		pool       *MultiSessionPool
		references int
	}
	entries := make([]ref, 0, min(len(m.clients)+len(m.retiring), 128))
	total := 0
	complete := true
	add := func(e *SharedClientEntry) {
		if p, ok := e.client.(*MultiSessionPool); ok {
			total++
			if len(entries) < 128 {
				entries = append(entries, ref{p, e.refCount})
			}
		}
	}
	for _, e := range m.clients {
		if ctx.Err() != nil {
			complete = false
			break
		}
		add(e)
	}
	for e := range m.retiring {
		if ctx.Err() != nil {
			complete = false
			break
		}
		add(e)
	}
	m.mu.Unlock()
	for _, e := range entries {
		if ctx.Err() != nil {
			complete = false
			break
		}
		s := e.pool.diagnostics()
		s.References = e.references
		pools = append(pools, s)
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].ID < pools[j].ID })
	return pools, total, complete
}
