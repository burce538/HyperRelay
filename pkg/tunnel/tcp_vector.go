package tunnel

import (
	"io"
	"net"
)

// Only the smux sender calls WriteBuffers. Descriptor storage belongs to this
// physical connection; payload ownership stays with the submitted requests.
// Keep Read on conn, including the server's already-consumed sniffing prefix.
type tcpVectorConn struct {
	net.Conn
	tcp     *net.TCPConn
	vectors [16][]byte
}

func withTCPVectorWrites(conn, physical net.Conn) net.Conn {
	tcp, ok := physical.(*net.TCPConn)
	if !ok {
		return conn
	}
	return &tcpVectorConn{Conn: conn, tcp: tcp}
}

func (c *tcpVectorConn) WriteBuffers(v [][]byte) (int, error) {
	var total int64
	for _, b := range v {
		total += int64(len(b))
	}
	storage := c.vectors[:]
	if len(v) > len(storage) {
		storage = make([][]byte, len(v))
	}
	copy(storage, v)
	bufs := net.Buffers(storage[:len(v)])
	n, err := bufs.WriteTo(c.tcp)
	clear(storage[:len(v)])
	if err == nil && n != total {
		err = io.ErrShortWrite
	}
	return int(n), err
}
