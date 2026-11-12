package smux

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

func TestRF05GracefulFINAndCleanupWakeRead(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			s := newUnitTestStream()
			s.sess.config.Version = version
			s.writeClosedOnce.Do(func() { close(s.chWriteClosed) })
			s.fin() // Real two-sided graceful cleanup closes both FIN and die.
			select {
			case <-s.die:
			default:
				t.Fatal("graceful cleanup did not complete")
			}
			for i := 0; i < 64; i++ {
				if err := s.waitRead(); err != io.EOF {
					t.Fatalf("graceful terminal wake returned %v (iteration %d)", err, i)
				}
			}
			if n, err := s.Read(make([]byte, 1)); n != 0 || err != io.EOF {
				t.Fatal("final read is not EOF", n, err)
			}
			if n, err := s.WriteTo(io.Discard); n != 0 || err != io.EOF {
				t.Fatal("final WriteTo is not EOF", n, err)
			}
		})
	}
}

func TestRF05FINWithBufferedDataAndCloseWakePreservesPayload(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			s := newUnitTestStream()
			s.sess.config.Version = version
			s.numRead = 1 // An earlier v2 read already sent the initial window update.
			want := []byte("buffered")
			owned := defaultAllocator.Get(len(want))
			copy(*owned, want)
			s.pushBytes(owned)
			select {
			case <-s.chReaderWakeup:
			default:
			}
			s.fin()
			s.sessionClose() // Reader may be waiting while a terminal close also wakes it.
			for i := 0; i < 64; i++ {
				if err := s.waitRead(); err != nil {
					t.Fatalf("buffered FIN wake returned %v", err)
				}
			}
			got, err := io.ReadAll(s)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatal("terminal wake lost buffered payload", string(got), err)
			}
		})
	}
}

func TestRF05ReadWakeKeepsAbortAndTransportErrors(t *testing.T) {
	for _, kind := range []string{"abort", "socket", "protocol", "deadline"} {
		t.Run(kind, func(t *testing.T) {
			s := newUnitTestStream()
			var want error
			switch kind {
			case "abort":
				want = io.ErrClosedPipe
				s.sessionClose()
			case "socket":
				want = errors.New("fixture socket failure")
				s.sess.socketReadError.Store(want)
				close(s.sess.chSocketReadError)
			case "protocol":
				want = ErrInvalidProtocol
				s.sess.protoError.Store(want)
				close(s.sess.chProtoError)
			case "deadline":
				want = ErrTimeout
				s.readDeadline.Store(time.Now().Add(-time.Second))
			}
			if err := s.waitRead(); !errors.Is(err, want) {
				t.Fatal("error changed to EOF or another error", err, want)
			}
		})
	}
}
