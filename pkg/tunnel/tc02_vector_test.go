package tunnel

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestTC02VectorWriteAndPeekPrefix(t *testing.T) {
	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.DialTCP("tcp", nil, l.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := l.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(3 * time.Second))
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	prefix := &PeekConn{Conn: server, r: io.MultiReader(bytes.NewReader([]byte{7}), server)}
	c := withTCPVectorWrites(prefix, server).(*tcpVectorConn)
	v := [][]byte{[]byte("header"), bytes.Repeat([]byte{9}, 60000), []byte("tail")}
	want := bytes.Join(v, nil)
	done := make(chan error, 1)
	go func() {
		n, e := c.WriteBuffers(v)
		if e == nil && n != len(want) {
			e = io.ErrShortWrite
		}
		done <- e
	}()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(client, got); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("vector payload mismatch: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(v[0], []byte("header")) || len(v[1]) != 60000 {
		t.Fatal("WriteBuffers mutated caller descriptors")
	}
	var b [1]byte
	if n, err := c.Read(b[:]); n != 1 || err != nil || b[0] != 7 {
		t.Fatalf("sniffed prefix lost: %d %v %v", n, err, b)
	}
}

func TestTC02UnknownTransportRetainsOriginalIO(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if withTCPVectorWrites(a, a) != a {
		t.Fatal("unknown transport acquired raw TCP capability")
	}
}
