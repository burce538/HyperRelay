package relay

import (
	"errors"
	"net"
	"net/netip"
	"hyperrelay/pkg/pool"
	"sync/atomic"
)

const PacketBatchSize = 16
const PacketBatchPayload = 60 * 1024
const PacketBatchFrame = 64 * 1024

func NativePacketBatchSupported() bool { return nativeBatchMode() == PacketNative }

// Batch support is explicit through every owner/authorization wrapper. A zero
// capability means serial fallback; never unwrap an unknown connection.
type PacketBatchMode uint8

const (
	PacketSerial PacketBatchMode = iota
	PacketNative
	PacketStream
)

type PacketBatchWriter interface {
	PacketBatchMode() PacketBatchMode
	// Return only the fully accepted prefix. Never retry that prefix.
	WritePacketBatch(packets [][]byte, scratch []byte) (int, error)
}

func BatchWriter(c net.Conn) (PacketBatchWriter, PacketBatchMode) {
	if w, ok := c.(PacketBatchWriter); ok {
		return w, w.PacketBatchMode()
	}
	return nil, PacketSerial
}
func (c *WorkerIO) PacketBatchMode() PacketBatchMode { _, m := BatchWriter(c.Conn); return m }
func (c *WorkerIO) WritePacketBatch(p [][]byte, b []byte) (int, error) {
	if c.Check != nil {
		if e := c.Check(); e != nil {
			return 0, e
		}
	}
	w, m := BatchWriter(c.Conn)
	if m == PacketSerial {
		return 0, errors.ErrUnsupported
	}
	return w.WritePacketBatch(p, b)
}

type Datagram struct {
	Data  []byte
	Addr  *net.UDPAddr
	Local netip.Addr
}

// Reader owns one legacy baseline slot. Extra slots exist only around a ready
// syscall, are charged to the existing process budget, and are returned before
// waiting in netpoll or on the next Read/Close. One reader is used by one worker.
type UDPBatchReader struct {
	conn          *net.UDPConn
	base          *[]byte
	extra         [PacketBatchSize - 1]pool.Packet
	messages      [PacketBatchSize]Datagram
	addresses     [PacketBatchSize]net.UDPAddr
	ips           [PacketBatchSize][16]byte
	batchBudget   *pool.ByteBudget
	batchMetadata int64
	destination   *atomic.Bool
	controls      *[PacketBatchSize][128]byte
}

func NewUDPBatchReader(c *net.UDPConn) *UDPBatchReader {
	return &UDPBatchReader{conn: c, base: pool.GetBuffer()}
}

func NewUDPBatchReaderWithDestination(c *net.UDPConn, enabled *atomic.Bool) *UDPBatchReader {
	r := NewUDPBatchReader(c)
	r.destination = enabled
	return r
}
func (r *UDPBatchReader) Release() {
	for i := range r.extra {
		r.extra[i].Release()
		r.extra[i] = pool.Packet{}
	}
	if r.batchBudget != nil {
		r.batchBudget.Release(r.batchMetadata)
		r.batchBudget = nil
		r.batchMetadata = 0
	}
}
func (r *UDPBatchReader) Close() {
	r.Release()
	r.controls = nil
	if r.base != nil {
		pool.PutBuffer(r.base)
		r.base = nil
	}
}

type nativePacketConn struct {
	*net.UDPConn
	reader *UDPBatchReader
}

func (c *nativePacketConn) PacketBatchMode() PacketBatchMode { return nativeBatchMode() }
func (c *nativePacketConn) WritePacketBatch(p [][]byte, _ []byte) (int, error) {
	return WriteUDPBatch(c.UDPConn, p, nil)
}

type PacketBatchReader interface {
	PacketBatchReadable() bool
	ReadPacketBatch() ([]Datagram, error)
	ReleasePacketBatch()
}

func BatchReader(c net.Conn) (PacketBatchReader, bool) {
	r, ok := c.(PacketBatchReader)
	return r, ok && r.PacketBatchReadable()
}
func (c *nativePacketConn) PacketBatchReadable() bool { return nativeBatchMode() == PacketNative }
func (c *nativePacketConn) ReadPacketBatch() ([]Datagram, error) {
	if c.reader == nil {
		c.reader = NewUDPBatchReader(c.UDPConn)
	}
	return c.reader.Read()
}
func (c *nativePacketConn) ReleasePacketBatch() {
	if c.reader != nil {
		c.reader.Release()
	}
}
func (c *nativePacketConn) releaseReader() {
	if c.reader != nil {
		c.reader.Close()
	}
}
func (c *WorkerIO) PacketBatchReadable() bool { _, ok := BatchReader(c.Conn); return ok }
func (c *WorkerIO) ReadPacketBatch() ([]Datagram, error) {
	if c.Check != nil {
		if e := c.Check(); e != nil {
			return nil, e
		}
	}
	r, ok := BatchReader(c.Conn)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return r.ReadPacketBatch()
}
func (c *WorkerIO) ReleasePacketBatch() {
	r, ok := BatchReader(c.Conn)
	if ok {
		r.ReleasePacketBatch()
	}
}
