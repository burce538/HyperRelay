package smux

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestHalfClosePreservesUnreadResponse(t *testing.T) {
	for _, version := range []int{1, 2} {
		left, right := net.Pipe()
		cfg := DefaultConfig()
		cfg.Version = version
		client, err := Client(left, cfg)
		if err != nil {
			t.Fatal(err)
		}
		server, err := Server(right, cfg)
		if err != nil {
			t.Fatal(err)
		}
		response := bytes.Repeat([]byte("unread-response"), 10000)
		written := make(chan error, 1)
		release := make(chan struct{})
		go func() {
			stream, err := server.AcceptStream()
			if err != nil {
				written <- err
				return
			}
			defer stream.Close()
			_, err = io.ReadAll(stream)
			if err == nil {
				_, err = stream.Write(response)
			}
			if err == nil {
				err = stream.CloseWrite()
			}
			written <- err
			<-release
		}()
		stream, err := client.OpenStream()
		if err != nil {
			t.Fatal(err)
		}
		_ = stream.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = stream.Write([]byte("request"))
		_ = stream.CloseWrite()
		select {
		case err := <-written:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("server did not send response and FIN")
		}
		time.Sleep(10 * time.Millisecond)
		data, err := io.ReadAll(stream)
		stream.Close()
		close(release)
		client.Close()
		server.Close()
		if err != nil || !bytes.Equal(data, response) {
			t.Errorf("version=%d received=%d want=%d err=%v", version, len(data), len(response), err)
		}
	}
}
