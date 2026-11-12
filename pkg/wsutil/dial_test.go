package wsutil

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Read actual masked wire frames: a larger message must use fewer fragments
// without changing payload, masking, FIN, or continuation semantics.
func TestFollowupWSWriteBufferWireFrames(t *testing.T) {
	for _, size := range []int{0, 32 * 1024} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			payload := bytes.Repeat([]byte{0x91, 0x23, 0, 0xff}, 16388)
			done := make(chan error, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					done <- err
					return
				}
				defer ws.Close()
				c := ws.NetConn()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				var got []byte
				frames := 0
				for {
					var h [2]byte
					if _, err = io.ReadFull(c, h[:]); err != nil {
						done <- err
						return
					}
					opcode := byte(0)
					if frames == 0 {
						opcode = 2
					}
					if h[0]&0x7f != opcode || h[1]&0x80 == 0 {
						done <- fmt.Errorf("invalid opcode or unmasked client frame: %x", h)
						return
					}
					n := uint64(h[1] & 0x7f)
					if n == 126 {
						var b [2]byte
						_, err = io.ReadFull(c, b[:])
						n = uint64(binary.BigEndian.Uint16(b[:]))
					}
					if n == 127 {
						var b [8]byte
						_, err = io.ReadFull(c, b[:])
						n = binary.BigEndian.Uint64(b[:])
					}
					if err != nil || n > uint64(len(payload)) {
						done <- fmt.Errorf("invalid frame length: %d %v", n, err)
						return
					}
					var mask [4]byte
					if _, err = io.ReadFull(c, mask[:]); err != nil {
						done <- err
						return
					}
					b := make([]byte, int(n))
					if _, err = io.ReadFull(c, b); err != nil {
						done <- err
						return
					}
					for i := range b {
						b[i] ^= mask[i%4]
					}
					got = append(got, b...)
					frames++
					if h[0]&0x80 != 0 {
						break
					}
				}
				if !bytes.Equal(got, payload) {
					done <- fmt.Errorf("payload changed")
					return
				}
				if size > 0 && frames > 3 || size == 0 && frames < 10 {
					done <- fmt.Errorf("unexpected fragments %d for buffer %d", frames, size)
					return
				}
				done <- ws.WriteMessage(websocket.BinaryMessage, got)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ws, _, err := DialContextWithWriteBuffer(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), size)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
			if err = ws.WriteMessage(websocket.BinaryMessage, payload); err != nil {
				t.Fatal(err)
			}
			_, got, err := ws.ReadMessage()
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("echo: %v", err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
