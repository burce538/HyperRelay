package tunnel

import (
	"context"
	"errors"
	"net"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
	"sync"
	"sync/atomic"
)

var ErrLogicalCapacity = errors.New("physical session logical capacity exhausted")

type poolChannel struct {
	net.Conn
	pool   *MultiSessionPool
	slot   int
	lease  *resource.Lease
	closed atomic.Bool
	work   atomic.Int64
	once   sync.Once
}

func (c *poolChannel) begin() bool {
	if c.closed.Load() {
		return false
	}
	for n := c.work.Load(); n > 0; n = c.work.Load() {
		if c.work.CompareAndSwap(n, n+1) {
			if c.closed.Load() {
				c.end()
				return false
			}
			return true
		}
	}
	return false
}
func (c *poolChannel) end() {
	if c.work.Add(-1) == 0 {
		c.lease.Release()
		c.pool.logicalSlots[c.slot].Add(-1)
		c.pool.channelMu.Lock()
		delete(c.pool.channels, c)
		c.pool.channelMu.Unlock()
		c.pool.channelWG.Done()
	}
}
func (c *poolChannel) BorrowIO() (net.Conn, func(), error) {
	if !c.begin() {
		return nil, nil, net.ErrClosed
	}
	conn, release, err := relay.BorrowIO(c.Conn)
	if err != nil {
		c.end()
		return nil, nil, err
	}
	view := &relay.WorkerIO{Conn: conn, Owner: c, Check: func() error {
		if c.closed.Load() {
			return net.ErrClosed
		}
		return nil
	}}
	return view, relay.ReleaseIO(release, c.end), nil
}
func (c *poolChannel) Read(b []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.end()
	return c.Conn.Read(b)
}
func (c *poolChannel) Write(b []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.end()
	return c.Conn.Write(b)
}
func (c *poolChannel) PacketBatchMode() relay.PacketBatchMode {
	_, mode := relay.BatchWriter(c.Conn)
	return mode
}
func (c *poolChannel) WritePacketBatch(p [][]byte, b []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.end()
	w, m := relay.BatchWriter(c.Conn)
	if m == relay.PacketSerial {
		return 0, errors.ErrUnsupported
	}
	return w.WritePacketBatch(p, b)
}
func (c *poolChannel) CloseWrite() error {
	if !c.begin() {
		return net.ErrClosed
	}
	defer c.end()
	return relay.CloseWrite(c.Conn)
}
func (c *poolChannel) Close() error {
	var err error
	c.once.Do(func() { c.closed.Store(true); err = c.Conn.Close(); c.end() })
	return err
}
func (p *MultiSessionPool) publish(conn net.Conn, slot int) (net.Conn, error) {
	p.channelMu.Lock()
	if p.closed.Load() {
		p.channelMu.Unlock()
		conn.Close()
		return nil, net.ErrClosed
	}
	lease := p.slotReservation.Fork()
	if lease == nil {
		p.channelMu.Unlock()
		conn.Close()
		return nil, net.ErrClosed
	}
	c := &poolChannel{Conn: conn, pool: p, slot: slot, lease: lease}
	c.work.Store(1)
	p.channels[c] = struct{}{}
	p.channelWG.Add(1)
	p.channelMu.Unlock()
	return p.observe(c, slot), nil
}
func (p *MultiSessionPool) selectSession(ctx context.Context) (Session, int, error) {
	start := int(atomic.AddUint64(&p.counter, 1) % uint64(p.poolSize))
	var last error
	for offset := 0; offset < p.poolSize; offset++ {
		slot := (start + offset) % p.poolSize
		claimed := false
		for n := p.logicalSlots[slot].Load(); n < p.logicalLimit; n = p.logicalSlots[slot].Load() {
			if p.logicalSlots[slot].CompareAndSwap(n, n+1) {
				claimed = true
				break
			}
		}
		if !claimed {
			continue
		}
		s, err := p.getSession(ctx, slot)
		if err == nil {
			return s, slot, nil
		}
		p.logicalSlots[slot].Add(-1)
		last = err
		if ctx.Err() != nil {
			return nil, slot, stageError(StagePhysical, err)
		}
	}
	if last != nil {
		return nil, start, stageError(StagePhysical, last)
	}
	return nil, start, &EstablishmentError{Stage: StageResource, Cause: ErrLogicalCapacity}
}
func (p *MultiSessionPool) closeChannels() {
	p.channelMu.Lock()
	all := make([]*poolChannel, 0, len(p.channels))
	for c := range p.channels {
		all = append(all, c)
	}
	p.channelMu.Unlock()
	queue := make(chan *poolChannel, len(all))
	var workers sync.WaitGroup
	for i := 0; i < 8 && i < len(all); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for c := range queue {
				c.Close()
			}
		}()
	}
	for _, c := range all {
		queue <- c
	}
	close(queue)
	workers.Wait()
	p.channelWG.Wait()
}
