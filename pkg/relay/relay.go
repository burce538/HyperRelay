// Package relay owns bidirectional stream shutdown semantics for both the
// ingress forwarder and tunnel egress, so EOF is handled consistently.
package relay

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// HalfCloseDrainTimeout bounds how long Streams waits for the reverse direction
// to finish after one side sends a clean EOF (FIN). Zero disables the bound.
var HalfCloseDrainTimeout = 30 * time.Second

const streamBufferSize = 32 * 1024

var streamBuffers = sync.Pool{New: func() any { return new([streamBufferSize]byte) }}
var bulkStreamBuffers = sync.Pool{New: func() any { return new([2 * streamBufferSize]byte) }}

// A construction-time I/O capability hint, never permission to bypass a wrapper.
func StreamWriteSize(dst io.Writer) int {
	if hint, ok := dst.(interface{ StreamWriteSize() int }); ok {
		return min(max(hint.StreamWriteSize(), streamBufferSize), 2*streamBufferSize)
	}
	return streamBufferSize
}

// io.CopyBuffer ignores supplied storage on these optimized paths. Select them
// before borrowing storage, while preserving io.Copy's interface priority and
// the methods exposed by accounting and policy wrappers.
func copyStream(dst io.Writer, src io.Reader) (int64, error) {
	if n, err, handled := CopyStreamSource(dst, src, nil); handled {
		return n, err
	}
	if _, ok := src.(io.WriterTo); ok {
		return io.Copy(dst, src)
	}
	if _, ok := dst.(io.ReaderFrom); ok {
		return io.Copy(dst, src)
	}
	if StreamWriteSize(dst) > streamBufferSize {
		buf := bulkStreamBuffers.Get().(*[2 * streamBufferSize]byte)
		defer bulkStreamBuffers.Put(buf)
		return io.CopyBuffer(dst, src, buf[:])
	}
	buf := streamBuffers.Get().(*[streamBufferSize]byte)
	defer streamBuffers.Put(buf)
	return io.CopyBuffer(dst, src, buf[:])
}

// CopyDirectTCP starts with a regular buffer and borrows a bulk buffer after
// one buffer's worth of data. Callers pass the metered I/O views.
func CopyDirectTCP(dst io.Writer, src io.Reader) (int64, error) {
	prefix := io.LimitedReader{R: src, N: streamBufferSize}
	small := streamBuffers.Get().(*[streamBufferSize]byte)
	n, err := io.CopyBuffer(dst, &prefix, small[:])
	streamBuffers.Put(small)
	if err != nil || prefix.N != 0 {
		return n, err
	}

	bulk := bulkStreamBuffers.Get().(*[2 * streamBufferSize]byte)
	defer bulkStreamBuffers.Put(bulk)
	m, err := io.CopyBuffer(dst, src, bulk[:])
	return n + m, err
}

func CloseWrite(conn net.Conn) error {
	if half, ok := conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return errors.ErrUnsupported
}

// Streams propagates a clean EOF only to the destination's write direction and
// lets the reverse direction drain. Errors (or unsupported half-close) abort both
// sides. It returns after both copy goroutines have released their buffers.
func Streams(left, right net.Conn) {
	// Raw tunnel egress connections opt in here. Ingress acquires before its
	// counting/policy wrappers; unknown wrappers keep the ordinary safe path.
	leftIO, releaseLeft, err := BorrowIO(left)
	if err != nil {
		_ = left.Close()
		_ = right.Close()
		return
	}
	defer releaseLeft()
	rightIO, releaseRight, err := BorrowIO(right)
	if err != nil {
		_ = left.Close()
		_ = right.Close()
		return
	}
	defer releaseRight()
	results := make(chan error, 2)
	var once sync.Once
	closeBoth := func() { once.Do(func() { _ = left.Close(); _ = right.Close() }) }
	pump := func(dst, src net.Conn) {
		_, err := copyStream(dst, src)
		// Some optimized WriterTo implementations (including smux) return
		// io.EOF explicitly, whereas the ordinary io.Copy path returns nil.
		if errors.Is(err, io.EOF) {
			err = nil
		}
		if err == nil {
			err = CloseWrite(dst)
		}
		results <- err
	}
	go pump(leftIO, rightIO)
	go pump(rightIO, leftIO)
	if err := <-results; err != nil {
		closeBoth()
		<-results
	} else if HalfCloseDrainTimeout > 0 {
		timer := time.NewTimer(HalfCloseDrainTimeout)
		select {
		case <-results:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
			closeBoth()
			<-results
		}
	} else {
		<-results
	}
	closeBoth()
}
