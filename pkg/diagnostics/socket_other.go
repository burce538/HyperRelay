//go:build !linux

package diagnostics

import "net"

func SocketBuffers(conn *net.UDPConn) SocketStats { return SocketStats{} }
