package relay

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// Embedding net.Conn deliberately hides native WriterTo/ReaderFrom methods,
// as accounting and policy wrappers do on the real forwarding path.
type countedStreamConn struct {
	net.Conn
	read, written atomic.Int64
}

func (c *countedStreamConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.read.Add(int64(n))
	return n, err
}
func (c *countedStreamConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.written.Add(int64(n))
	return n, err
}
func (c *countedStreamConn) CloseWrite() error { return CloseWrite(c.Conn) }

func streamContentPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.DialTCP("tcp4", nil, l.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	server, err := l.AcceptTCP()
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

func TestStreamsLargeContentAndHalfClose(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(fmt.Sprintf("counted=%t", wrapped), func(t *testing.T) {
			client, left := streamContentPair(t)
			target, right := streamContentPair(t)
			_ = client.SetDeadline(time.Now().Add(10 * time.Second))
			_ = target.SetDeadline(time.Now().Add(10 * time.Second))
			var l, r net.Conn = left, right
			var lc, rc *countedStreamConn
			if wrapped {
				lc, rc = &countedStreamConn{Conn: left}, &countedStreamConn{Conn: right}
				l, r = lc, rc
			}
			request, response := make([]byte, 4*1024*1024+17), make([]byte, 5*1024*1024+31)
			for i := range request {
				request[i] = byte(i*31 + 7)
			}
			for i := range response {
				response[i] = byte(i*17 + 3)
			}
			done, server := make(chan struct{}), make(chan error, 1)
			go func() { Streams(l, r); close(done) }()
			go func() {
				got, err := io.ReadAll(target)
				if err != nil {
					server <- err
					return
				}
				if !bytes.Equal(got, request) {
					server <- fmt.Errorf("request content changed: %d bytes", len(got))
					return
				}
				if _, err = io.Copy(target, bytes.NewReader(response)); err == nil {
					err = target.CloseWrite()
				}
				server <- err
			}()
			if _, err := io.Copy(client, bytes.NewReader(request)); err != nil {
				t.Fatal(err)
			}
			if err := client.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, response) {
				t.Fatalf("response content changed: %d bytes", len(got))
			}
			if err := <-server; err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("copy pumps survived bidirectional EOF")
			}
			if wrapped && (lc.read.Load() != int64(len(request)) || rc.written.Load() != int64(len(request)) || rc.read.Load() != int64(len(response)) || lc.written.Load() != int64(len(response))) {
				t.Fatal("counting wrapper was bypassed or bytes were duplicated")
			}
		})
	}
}

type readSizeRecorder struct {
	reader  io.Reader
	largest int
}

func (r *readSizeRecorder) Read(p []byte) (int, error) {
	r.largest = max(r.largest, len(p))
	return r.reader.Read(p)
}

func TestCopyDirectTCPGrowsAfterInitialBuffer(t *testing.T) {
	for _, tc := range []struct {
		size, wantReadSize int
	}{
		{streamBufferSize - 1, streamBufferSize},
		{3*streamBufferSize + 17, 2 * streamBufferSize},
	} {
		t.Run(fmt.Sprint(tc.size), func(t *testing.T) {
			data := make([]byte, tc.size)
			for i := range data {
				data[i] = byte(i ^ (i >> 8))
			}
			input := &readSizeRecorder{reader: bytes.NewReader(data)}
			var output bytes.Buffer
			n, err := CopyDirectTCP(struct{ io.Writer }{&output}, input)
			if err != nil || n != int64(len(data)) || !bytes.Equal(data, output.Bytes()) {
				t.Fatalf("copied %d of %d bytes, err=%v", n, len(data), err)
			}
			if input.largest != tc.wantReadSize {
				t.Fatalf("largest read %d, want %d", input.largest, tc.wantReadSize)
			}
		})
	}
}
