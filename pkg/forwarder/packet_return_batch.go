package forwarder

import (
	"errors"
	"net"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/relay"
)

type packetBatchReturnPath interface {
	WritePacketBatchToUDP([][]byte, *net.UDPAddr) (int, error)
}

func (l *ListenerLease) WritePacketBatchToUDP(p [][]byte, addr *net.UDPAddr) (int, error) {
	e := l.endpoint
	e.mu.RLock()
	valid := !l.closed && e.current == l
	e.mu.RUnlock()
	if !valid {
		return 0, net.ErrClosed
	}
	return relay.WriteUDPBatch(e.udp, p, addr)
}

// Only known native readers and explicit return leases may batch. Unknown
// wrappers and limited flows keep the existing single-message path.
func (f *PacketEngine) nativeReturn(receiver net.Conn, s *UDPSession, addr *net.UDPAddr, onTraffic func(uint, uint64)) bool {
	reader, ok := relay.BatchReader(receiver)
	if !ok || f.limited || !relay.NativePacketBatchSupported() {
		return false
	}
	var write func([][]byte, *net.UDPAddr) (int, error)
	switch p := f.returnPath.(type) {
	case packetBatchReturnPath:
		write = p.WritePacketBatchToUDP
	case *net.UDPConn:
		write = func(b [][]byte, a *net.UDPAddr) (int, error) { return relay.WriteUDPBatch(p, b, a) }
	default:
		return false
	}
	defer reader.ReleasePacketBatch()
	var packets [relay.PacketBatchSize][]byte
	for {
		messages, e := reader.ReadPacketBatch()
		if e != nil {
			if !f.closed.Load() && !s.isClosed() {
				f.readErrors.Add(1)
				f.lb.UDPFailed(s.target)
			}
			return true
		}
		arrived := packetNow()
		for i, m := range messages {
			packets[i] = m.Data
		}
		for first := 0; first < len(messages); {
			checked := arrived
			if first > 0 {
				checked = packetNow()
			}
			if s.ctx.Err() != nil {
				return true
			}
			if checked-arrived >= int64(DefaultUDPPacketMaxWait) {
				f.returnExpiredDrops.Add(uint64(len(messages) - first))
				break
			}
			s.packetActivity(checked)
			n, err := write(packets[first:len(messages)], addr)
			if n < 0 || n > len(messages)-first {
				err = errors.New("invalid native return prefix")
				n = 0
			}
			for _, p := range packets[first : first+n] {
				if len(p) > 0 && onTraffic != nil {
					onTraffic(f.ruleID, uint64(len(p)))
				}
				if diagnostics.Enabled.Load() {
					f.returnPackets.Add(1)
					f.returnBytes.Add(uint64(len(p)))
				}
			}
			first += n
			if err != nil || n == 0 {
				if !f.closed.Load() && !s.isClosed() {
					f.writeErrors.Add(1)
				}
				return true
			}
		}
		reader.ReleasePacketBatch()
	}
}
