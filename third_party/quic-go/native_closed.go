package quic

import (
	"github.com/quic-go/quic-go/nativebudget"
	"net"
	"sync"
	"time"
)

// nativeClosed owns a tombstone's retained packet, CID map entries and timer.
// Close and expiry join any retransmission callback before refunding its claim.
type nativeClosed struct {
	mu      sync.Mutex
	closed  bool
	handler packetHandler
	timer   *time.Timer
	memory  nativebudget.Claim
	payload []byte
	retire  func()
}

func (c *nativeClosed) handlePacket(p receivedPacket) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		if p.buffer != nil {
			p.buffer.Release()
		}
		return
	}
	c.handler.handlePacket(p)
}
func (c *nativeClosed) destroy(error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.handler = nil
	c.payload = nil
	retire := c.retire
	c.retire = nil
	c.mu.Unlock()
	if retire != nil {
		retire()
	}
	c.memory.Release()
}
func (c *nativeClosed) closeWithTransportError(TransportErrorCode) { c.destroy(nil) }
func (c *nativeClosed) retransmit(t *Transport, addr net.Addr, info packetInfo) {
	// Called while c.mu holds the payload owner. Each queued copy owns its claim.
	t.mutex.Lock()
	closed := t.closeErr != nil
	t.mutex.Unlock()
	if closed {
		return
	}
	var claim nativebudget.Claim
	if !claim.Acquire(t.NativeMemoryBudget, int64(len(c.payload))+128) {
		return
	}
	packet := closePacket{payload: append([]byte(nil), c.payload...), addr: addr, info: info, memory: claim}
	select {
	case t.closeQueue <- packet:
	default:
		packet.memory.Release()
	}
}
