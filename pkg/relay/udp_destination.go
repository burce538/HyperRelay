package relay

import (
	"errors"
	"net"
	"net/netip"
	"strconv"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// EnableUDPDestination requests the destination address of incoming datagrams.
// A wildcard listener's LocalAddr does not identify the address used by clients.
func EnableUDPDestination(conn *net.UDPConn) error {
	v4 := ipv4.NewPacketConn(conn).SetControlMessage(ipv4.FlagDst, true)
	v6 := ipv6.NewPacketConn(conn).SetControlMessage(ipv6.FlagDst|ipv6.FlagInterface, true)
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
			if address.IsLinkLocalUnicast() && v6.IfIndex > 0 {
				address = address.WithZone(strconv.Itoa(v6.IfIndex))
			}
			return address.Unmap()
		}
	}
	return netip.Addr{}
}

// WriteUDPFrom keeps replies to a wildcard listener on the receiving address.
func WriteUDPFrom(conn *net.UDPConn, data []byte, peer *net.UDPAddr, source netip.Addr) (int, error) {
	var control []byte
	if source.Is4() {
		control = (&ipv4.ControlMessage{Src: net.IP(source.AsSlice())}).Marshal()
	} else {
		ifIndex, _ := strconv.Atoi(source.Zone())
		control = (&ipv6.ControlMessage{Src: net.IP(source.AsSlice()), IfIndex: ifIndex}).Marshal()
	}
	if len(control) == 0 {
		return 0, errors.New("UDP reply source address unavailable")
	}
	n, _, err := conn.WriteMsgUDP(data, control, peer)
	return n, err
}
