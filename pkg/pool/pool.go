package pool

import "sync"

// BufferSize covers maximum UDP payloads and tunnel framing. TCP byte streams
// use a separate copy buffer in package relay.
const BufferSize = 66 * 1024

var bufferPool = sync.Pool{
	New: func() interface{} {
		b := make([]byte, BufferSize)
		return &b
	},
}

// GetBuffer 从对象池获取一个高复用缓冲区
func GetBuffer() *[]byte {
	buf := bufferPool.Get().(*[]byte)
	*buf = (*buf)[:BufferSize]
	return buf
}

// PutBuffer 将缓冲区归还到对象池
func PutBuffer(buf *[]byte) {
	// Callers may shorten the slice to a packet's length. Restore the complete
	// writable range before another path borrows it; reject foreign buffers.
	if buf != nil && cap(*buf) == BufferSize {
		*buf = (*buf)[:BufferSize]
		bufferPool.Put(buf)
	}
}
