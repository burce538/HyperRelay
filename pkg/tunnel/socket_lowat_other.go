//go:build !linux

package tunnel

import "net"

// Other platforms keep their existing TCP queue behavior.
func setTunnelTCPNotSentLowat(_ uintptr) {}

func tuneAcceptedTunnelTCP(_ *net.TCPConn) {}
