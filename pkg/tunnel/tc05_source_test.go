package tunnel

import (
	"bytes"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtaci/smux"
	"hyperrelay/pkg/relay"
)

type tc05Sink struct {
	bytes.Buffer
	mode    string
	revoked *atomic.Bool
}

func (s *tc05Sink) Write(b []byte) (int, error) {
	if s.mode == "partial" {
		return 7, io.ErrShortWrite
	}
	n, err := s.Buffer.Write(b)
	if s.mode == "revoke" {
		s.revoked.Store(true)
	}
	return n, err
}

func TestTC05ManagedReadKeepsChecksAndReadReceipts(t *testing.T) {
	for _, mode := range []string{"full", "partial", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			left, right := net.Pipe()
			cfg := smux.DefaultConfig()
			cfg.KeepAliveDisabled = true
			client, err := smux.Client(left, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			server, err := smux.Server(right, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			stream, err := client.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			peer, err := server.AcceptStream()
			if err != nil {
				t.Fatal(err)
			}
			_ = stream.SetDeadline(time.Now().Add(3 * time.Second))
			want := bytes.Repeat([]byte("source-buffer"), 10000)
			go func() { _, _ = peer.Write(want); _ = peer.CloseWrite() }()
			managed := newManagedStream(stream)
			defer managed.Close()
			var revoked atomic.Bool
			stats := &slotCounters{}
			worker := &relay.WorkerIO{Conn: managed, Owner: managed, Check: func() error {
				if revoked.Load() {
					return net.ErrClosed
				}
				return nil
			}}
			source := &observedConn{Conn: worker, stats: stats}
			sink := &tc05Sink{mode: mode, revoked: &revoked}
			n, err, handled := relay.CopyStreamSource(sink, source, nil)
			if !handled {
				t.Fatal("managed smux copy capability lost")
			}
			switch mode {
			case "full":
				if err != nil && !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				if n != int64(len(want)) || !bytes.Equal(want, sink.Bytes()) || stats.readBytes.Load() != uint64(len(want)) {
					t.Fatal("payload/read receipt mismatch")
				}
			case "partial":
				if n != 7 || !errors.Is(err, io.ErrShortWrite) || stats.readBytes.Load() <= 7 {
					t.Fatalf("partial receipt %d %v %d", n, err, stats.readBytes.Load())
				}
			case "revoke":
				if !errors.Is(err, net.ErrClosed) || n <= 0 || n >= int64(len(want)) || n != int64(sink.Len()) {
					t.Fatalf("revocation bypassed: %d %v", n, err)
				}
			}
		})
	}
}
