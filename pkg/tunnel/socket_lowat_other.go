//go:build !linux

package tunnel

import (
	"net"
	"time"
)

// Other platforms keep their existing TCP queue behavior.
func setTunnelTCPNotSentLowat(_ uintptr) {}

func tuneTunnelTCPWriteQueue(_ *net.TCPConn) {}

func tunnelTCPRTT(_ net.Conn) time.Duration { return 0 }
