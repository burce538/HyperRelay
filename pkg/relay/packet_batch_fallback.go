//go:build !(linux && (amd64 || arm64))

package relay

import (
	"io"
	"net"
)

func nativeBatchMode() PacketBatchMode { return PacketSerial }
func (r *UDPBatchReader) Read() ([]Datagram, error) {
	r.Release()
	if r.destination != nil && r.destination.Load() {
		var control [128]byte
		n, oob, _, address, err := r.conn.ReadMsgUDP(*r.base, control[:])
		if err != nil {
			return nil, err
		}
		r.messages[0] = Datagram{Data: (*r.base)[:n], Addr: address, Local: udpDestination(control[:oob])}
		return r.messages[:1], nil
	}
	n, a, e := r.conn.ReadFromUDP(*r.base)
	if e != nil {
		return nil, e
	}
	r.messages[0] = Datagram{Data: (*r.base)[:n], Addr: a}
	return r.messages[:1], nil
}
func WriteUDPBatch(c *net.UDPConn, p [][]byte, a *net.UDPAddr) (int, error) {
	for i, b := range p {
		var n int
		var e error
		if a == nil {
			n, e = c.Write(b)
		} else {
			n, e = c.WriteToUDP(b, a)
		}
		if e != nil {
			return i, e
		}
		if n != len(b) {
			return i, io.ErrShortWrite
		}
	}
	return len(p), nil
}
