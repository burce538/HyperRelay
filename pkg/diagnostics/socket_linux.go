package diagnostics

import (
	"golang.org/x/sys/unix"
	"net"
)

// Linux reports SO_RCVBUF/SO_SNDBUF including the kernel's bookkeeping factor.
func SocketBuffers(conn *net.UDPConn) SocketStats {
	var s SocketStats
	raw, err := conn.SyscallConn()
	if err != nil {
		return s
	}
	err = raw.Control(func(fd uintptr) {
		r, re := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF)
		w, we := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SNDBUF)
		if re == nil && we == nil {
			s.Available, s.ReadBytes, s.WriteBytes = true, r, w
		}
	})
	if err != nil {
		s.Available = false
	}
	return s
}
