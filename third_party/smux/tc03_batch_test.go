package smux

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

type tc03PrefixWriter struct {
	limit int
	err   error
	got   []byte
	calls int
}

func (w *tc03PrefixWriter) Write(b []byte) (int, error) {
	w.calls++
	w.got = append(w.got, b...)
	n := w.limit
	if n > len(b) {
		n = len(b)
	}
	return n, w.err
}
func (w *tc03PrefixWriter) WriteBuffers(v [][]byte) (int, error) {
	return w.Write(bytes.Join(v, nil))
}

func TestTC03TwoFramesPreserveWireAndPartialReceipts(t *testing.T) {
	data := bytes.Repeat([]byte{13}, 64*1024)
	frame := newFrame(1, cmdPSH, 19)
	frame.data = data
	req := writeRequest{frame: frame, splitAt: 32768}
	wireLen := len(data) + 2*headerSize
	broken := errors.New("physical failure")
	for _, vector := range []bool{false, true} {
		for _, sample := range [][2]int{{0, 0}, {4, 0}, {8, 0}, {10, 2}, {32776, 32768}, {32780, 32768}, {32784, 32768}, {wireLen - 1, 65535}, {wireLen, 65536}} {
			end, want := sample[0], sample[1]
			for _, physicalErr := range []error{nil, broken} {
				w := &tc03PrefixWriter{limit: end, err: physicalErr}
				var vw frameVectorWriter
				if vector {
					vw = w
				}
				n, err := writeRequestPayload(w, vw, req, make([]byte, wireLen), make([][]byte, 4))
				if n != want || w.calls != 1 {
					t.Fatalf("prefix %d: n=%d want=%d calls=%d", end, n, want, w.calls)
				}
				if physicalErr != nil && !errors.Is(err, physicalErr) {
					t.Fatalf("lost physical error: %v", err)
				}
				if physicalErr == nil && end < wireLen && !errors.Is(err, io.ErrShortWrite) {
					t.Fatalf("short write accepted: %v", err)
				}
				if physicalErr == nil && end == wireLen && err != nil {
					t.Fatal(err)
				}
				for _, offset := range []int{0, 32776} {
					h := w.got[offset : offset+8]
					if h[0] != 1 || h[1] != cmdPSH || binary.LittleEndian.Uint16(h[2:]) != 32768 || binary.LittleEndian.Uint32(h[4:]) != 19 {
						t.Fatal("wire frame changed")
					}
					if !bytes.Equal(w.got[offset+8:offset+8+32768], data[:32768]) {
						t.Fatal("payload changed")
					}
				}
			}
		}
	}
}

func TestTC03ControlFramesRemainUnsplit(t *testing.T) {
	for _, cmd := range []byte{cmdSYN, cmdFIN, cmdNOP} {
		req := writeRequest{frame: newFrame(1, cmd, 5)}
		w := &tc03PrefixWriter{limit: 8}
		if n, err := writeRequestPayload(w, nil, req, make([]byte, 65552), nil); n != 0 || err != nil || len(w.got) != 8 || w.got[1] != cmd {
			t.Fatalf("control=%d n=%d err=%v", cmd, n, err)
		}
	}
}
