package tunnel

import (
	"net"
	"sync"

	"github.com/sirupsen/logrus"
	"golang.org/x/sys/unix"
)

const tunnelTCPNotSentLowatBytes = 64 * 1024

var tcpNotSentLowatWarning sync.Once

// Keep bulk streams from filling the multiplexed transport with megabytes of
// unsent data. This is a write-readiness threshold, not an in-flight byte limit
// or a strict queue/latency bound; kernel segmentation may overshoot it.
func setTunnelTCPNotSentLowat(fd uintptr) {
	if err := unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, tunnelTCPNotSentLowatBytes); err != nil {
		// The latency hint is optional: an older/restricted kernel must still
		// be able to establish a tunnel using its existing TCP behavior.
		warnTCPNotSentLowat(err)
	}
}

// Linux does not inherit this option from the listening socket. Apply only
// the queue hint here; resetting SO_RCVBUF after the handshake is avoided.
func tuneAcceptedTunnelTCP(conn *net.TCPConn) {
	raw, err := conn.SyscallConn()
	if err == nil {
		err = raw.Control(setTunnelTCPNotSentLowat)
	}
	if err != nil {
		warnTCPNotSentLowat(err)
	}
}

func warnTCPNotSentLowat(err error) {
	tcpNotSentLowatWarning.Do(func() {
		logrus.WithError(err).Warn("TCP_NOTSENT_LOWAT unavailable; retaining OS TCP write queue behavior")
	})
}
