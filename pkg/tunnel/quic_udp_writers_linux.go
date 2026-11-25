package tunnel

import (
	"errors"
	"net"
	"sync/atomic"
)

const quicUDPWriterCount = 4

// Keep one bound socket and one receive loop. Each writer has its own Go
// poll descriptor and write lock, but sends from the same local endpoint.
type quicUDPListenerSocket struct {
	*net.UDPConn
	writers [quicUDPWriterCount]*net.UDPConn
	next    atomic.Uint64
}

func wrapQUICListenerSocket(conn *net.UDPConn) net.PacketConn {
	socket := &quicUDPListenerSocket{UDPConn: conn}
	socket.writers[0] = conn
	for i := 1; i < len(socket.writers); i++ {
		file, err := conn.File()
		if err != nil {
			_ = socket.closeExtraWriters()
			return conn
		}
		writer, err := net.FilePacketConn(file)
		_ = file.Close()
		if err != nil {
			_ = socket.closeExtraWriters()
			return conn
		}
		// FilePacketConn returns a UDPConn for a descriptor obtained from UDPConn.File.
		socket.writers[i] = writer.(*net.UDPConn)
	}
	return socket
}

func (c *quicUDPListenerSocket) WriteMsgUDP(data, oob []byte, remote *net.UDPAddr) (int, int, error) {
	return c.writers[c.next.Add(1)%quicUDPWriterCount].WriteMsgUDP(data, oob, remote)
}

func (c *quicUDPListenerSocket) closeExtraWriters() error {
	var err error
	for _, writer := range c.writers[1:] {
		if writer != nil {
			err = errors.Join(err, writer.Close())
		}
	}
	return err
}

func (c *quicUDPListenerSocket) Close() error {
	return errors.Join(c.UDPConn.Close(), c.closeExtraWriters())
}
