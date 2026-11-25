package tunnel

import (
	"net"
	"sync"
	"time"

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

// Apply the write queue hint to an established socket. Receive window
// negotiation and the socket buffer settings are independent of this hint.
func tuneTunnelTCPWriteQueue(conn *net.TCPConn) {
	raw, err := conn.SyscallConn()
	if err == nil {
		err = raw.Control(setTunnelTCPNotSentLowat)
	}
	if err != nil {
		warnTCPNotSentLowat(err)
	}
}

func tunnelTCPRTT(conn net.Conn) time.Duration {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return 0
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return 0
	}
	var rtt time.Duration
	_ = raw.Control(func(fd uintptr) {
		if info, err := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO); err == nil {
			rtt = time.Duration(info.Rtt) * time.Microsecond
		}
	})
	return rtt
}

func warnTCPNotSentLowat(err error) {
	tcpNotSentLowatWarning.Do(func() {
		logrus.WithError(err).Warn("TCP_NOTSENT_LOWAT unavailable; retaining OS TCP write queue behavior")
	})
}
