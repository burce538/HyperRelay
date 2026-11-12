package pool

import "testing"

func TestReturnedBufferRestoresFullLength(t *testing.T) {
	for _, size := range []int{0, 1, 64, 1400, 60000} {
		data := make([]byte, BufferSize)
		data = data[:size]
		PutBuffer(&data)
		if len(data) != BufferSize {
			t.Fatalf("returned buffer length=%d, want %d (previous packet=%d)", len(data), BufferSize, size)
		}
		buf := GetBuffer()
		if len(*buf) != BufferSize || cap(*buf) != BufferSize {
			t.Fatalf("borrowed buffer len/cap=%d/%d", len(*buf), cap(*buf))
		}
		PutBuffer(buf)
	}
}
