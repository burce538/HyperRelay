package tunnel

import "syscall"

const tunnelTCPBufferBytes = 4 * 1024 * 1024

// Set buffers before connect/listen so the TCP handshake uses the intended
// receive window. Enlarging SO_RCVBUF after Accept/Connect can leave a small
// negotiated window while also disabling the socket's receive autotuning.
func tunnelTCPControl(_, _ string, raw syscall.RawConn) error {
	return controlTunnelTCP(raw, true)
}

func tunnelTCPListenControl(_, _ string, raw syscall.RawConn) error {
	return controlTunnelTCP(raw, false)
}

func controlTunnelTCP(raw syscall.RawConn, tuneWrites bool) error {
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		optionErr = setTunnelTCPBuffers(fd)
		if optionErr == nil && tuneWrites {
			setTunnelTCPNotSentLowat(fd)
		}
	}); err != nil {
		return err
	}
	return optionErr
}
