package probe

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
)

// sockstat reports in-use sockets in the Node's network namespace. This
// includes listeners and does not enumerate sockets or process descriptors.
func collectSocketCounts() (tcp, udp *uint64) {
	ipv4, err := os.ReadFile("/proc/net/sockstat")
	if err != nil {
		return nil, nil
	}
	tcp, udp = socketCounts(string(ipv4), "TCP:", "UDP:")
	ipv6, err := os.ReadFile("/proc/net/sockstat6")
	if errors.Is(err, os.ErrNotExist) {
		return tcp, udp // The kernel does not expose IPv6 in this namespace.
	}
	if err != nil {
		return nil, nil
	}
	tcp6, udp6 := socketCounts(string(ipv6), "TCP6:", "UDP6:")
	return addSocketCounts(tcp, tcp6), addSocketCounts(udp, udp6)
}

func socketCounts(data, tcpLabel, udpLabel string) (tcp, udp *uint64) {
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "inuse" || (fields[0] != tcpLabel && fields[0] != udpLabel) {
			continue
		}
		count, err := strconv.ParseUint(fields[2], 10, 64)
		if err != nil {
			continue
		}
		if fields[0] == tcpLabel {
			tcp = &count
		} else {
			udp = &count
		}
	}
	return tcp, udp
}

func addSocketCounts(v4, v6 *uint64) *uint64 {
	if v4 == nil || v6 == nil || *v6 > math.MaxUint64-*v4 {
		return nil
	}
	total := *v4 + *v6
	return &total
}
