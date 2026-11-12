package relay

import (
	"errors"
	"net"
	"net/netip"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// EnableUDPDestination requests the destination address of incoming datagrams.
// A wildcard listener's LocalAddr does not identify the address used by clients.
func EnableUDPDestination(conn *net.UDPConn) error {
	v4 := ipv4.NewPacketConn(conn).SetControlMessage(ipv4.FlagDst, true)
	v6 := ipv6.NewPacketConn(conn).SetControlMessage(ipv6.FlagDst, true)
	if v4 != nil && v6 != nil {
		return errors.Join(v4, v6)
	}
	return nil
}

func udpDestination(oob []byte) netip.Addr {
	if len(oob) == 0 {
		return netip.Addr{}
	}
	var v4 ipv4.ControlMessage
	if v4.Parse(oob) == nil {
		if address, ok := netip.AddrFromSlice(v4.Dst); ok {
			return address.Unmap()
		}
	}
	var v6 ipv6.ControlMessage
	if v6.Parse(oob) == nil {
		if address, ok := netip.AddrFromSlice(v6.Dst); ok {
			return address.Unmap()
		}
	}
	return netip.Addr{}
}
