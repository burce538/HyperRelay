package tunnel

import (
	"fmt"
	"syscall"
)

func setTunnelTCPBuffers(fd uintptr) error {
	if err := syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, tunnelTCPBufferBytes); err != nil {
		return fmt.Errorf("set tunnel TCP receive buffer: %w", err)
	}
	if err := syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, tunnelTCPBufferBytes); err != nil {
		return fmt.Errorf("set tunnel TCP send buffer: %w", err)
	}
	return nil
}
