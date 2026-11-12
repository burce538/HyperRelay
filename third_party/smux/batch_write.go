package smux

import (
	"encoding/binary"
	"io"
)

const maxStreamWriteBatch = 64 * 1024

// Hint only: two existing wire frames can share one cancellable submission.
// v2 retains its original sliding-window submission algorithm.
func (s *stream) StreamWriteSize() int {
	if s.sess.config.Version != 1 {
		return s.frameSize
	}
	n := 2 * s.frameSize
	if n > maxStreamWriteBatch {
		n = maxStreamWriteBatch
	}
	return n
}

type frameVectorWriter interface {
	WriteBuffers([][]byte) (int, error)
}

func putFrameHeader(b []byte, f Frame, size int) {
	b[0], b[1] = f.ver, f.cmd
	binary.LittleEndian.PutUint16(b[2:], uint16(size))
	binary.LittleEndian.PutUint32(b[4:], f.sid)
}

// One scheduler item has at most two same-stream data frames. It preserves
// the existing per-stream order and does not wait to collect other requests.
func writeRequestPayload(conn io.Writer, vector frameVectorWriter, req writeRequest, scratch []byte, vec [][]byte) (int, error) {
	data, first := req.frame.data, len(req.frame.data)
	if req.splitAt > 0 {
		first = req.splitAt
	}
	putFrameHeader(scratch, req.frame, first)
	wireBytes := headerSize + len(data)
	if req.splitAt > 0 {
		wireBytes += headerSize
	}
	var n int
	var err error
	if vector != nil {
		vec[0], vec[1] = scratch[:headerSize], data[:first]
		count := 2
		if req.splitAt > 0 {
			putFrameHeader(scratch[headerSize:], req.frame, len(data)-first)
			vec[2], vec[3] = scratch[headerSize:2*headerSize], data[first:]
			count = 4
		}
		n, err = vector.WriteBuffers(vec[:count])
		for i := range vec {
			vec[i] = nil
		}
	} else {
		copy(scratch[headerSize:], data[:first])
		if req.splitAt > 0 {
			offset := headerSize + first
			putFrameHeader(scratch[offset:], req.frame, len(data)-first)
			copy(scratch[offset+headerSize:], data[first:])
		}
		n, err = conn.Write(scratch[:wireBytes])
	}
	if err == nil && n != wireBytes {
		err = io.ErrShortWrite
	}
	// Map a physical prefix to business bytes, excluding both frame headers.
	payload := framePayloadPrefix(n-headerSize, first)
	if req.splitAt > 0 {
		payload += framePayloadPrefix(n-2*headerSize-first, len(data)-first)
	}
	return payload, err
}

func framePayloadPrefix(n, limit int) int {
	if n < 0 {
		return 0
	}
	if n > limit {
		return limit
	}
	return n
}
