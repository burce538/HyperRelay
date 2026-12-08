package forwarder

import (
	"encoding/binary"
	"net"
	"net/netip"
)

func udpProxyV2Header(buffer *[52]byte, source, destination netip.AddrPort) []byte {
	src, dst := source.Addr().Unmap(), destination.Addr().Unmap()
	if !src.IsValid() || !dst.IsValid() || dst.IsUnspecified() || src.Is4() != dst.Is4() {
		return nil
	}
	copy(buffer[:], "\r\n\r\n\x00\r\nQUIT\n")
	buffer[12] = 0x21 // version 2, PROXY command
	addressEnd := 48
	if src.Is4() {
		buffer[13] = 0x12 // IPv4, datagram
		s, d := src.As4(), dst.As4()
		copy(buffer[16:20], s[:])
		copy(buffer[20:24], d[:])
		addressEnd = 24
	} else {
		buffer[13] = 0x22 // IPv6, datagram
		s, d := src.As16(), dst.As16()
		copy(buffer[16:32], s[:])
		copy(buffer[32:48], d[:])
	}
	binary.BigEndian.PutUint16(buffer[14:16], uint16(addressEnd+4-16))
	binary.BigEndian.PutUint16(buffer[addressEnd:addressEnd+2], source.Port())
	binary.BigEndian.PutUint16(buffer[addressEnd+2:addressEnd+4], destination.Port())
	return buffer[:addressEnd+4]
}

func (f *UDPForwarder) handleDatagram(data []byte, source *net.UDPAddr, destination netip.AddrPort, onTraffic func(uint, uint64), arrival int64) error {
	var local netip.Addr
	if f.sourceBind {
		local = destination.Addr().Unmap()
		if !local.IsValid() || local.IsUnspecified() || local.IsMulticast() {
			f.observeInbound(len(data))
			f.resourceDrops.Add(1)
			return nil
		}
	}
	if !f.proxyV2 && !f.sourceBind {
		return f.handleManagedPacketAt(data, source, onTraffic, arrival)
	}
	var buffer [52]byte
	var header []byte
	if f.proxyV2 && source != nil {
		header = udpProxyV2Header(&buffer, source.AddrPort(), destination)
	}
	const maxUDPPayload = 65507
	if f.proxyV2 && (len(header) == 0 || len(data)+len(header) > maxUDPPayload) {
		f.observeInbound(len(data))
		f.resourceDrops.Add(1)
		return nil
	}
	return f.handleManagedDatagram(data, header, source, local, onTraffic, arrival)
}
