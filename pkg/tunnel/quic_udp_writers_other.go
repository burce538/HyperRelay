//go:build !linux

package tunnel

import "net"

func wrapQUICListenerSocket(conn *net.UDPConn) net.PacketConn { return conn }
