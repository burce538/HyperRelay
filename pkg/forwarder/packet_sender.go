package forwarder

import (
	"errors"
	"io"
	"net"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
)

// The existing one-worker-per-session sender collects only ready packets.
// Prefetched packets keep their queue reservations until expiry or submission.
func (f *PacketEngine) sendPackets(sender net.Conn, s *UDPSession, onTraffic func(uint, uint64)) error {
	writer, mode := relay.BatchWriter(sender)
	if f.limited {
		mode = relay.PacketSerial
	}
	var held [relay.PacketBatchSize]queuedPacket
	var payloads [relay.PacketBatchSize][]byte
	count := 0
	defer func() {
		for i := 0; i < count; i++ {
			s.queueSlots.Release()
			held[i].packet.Release()
		}
	}()
	for {
		if count == 0 {
			first, ok := <-s.sendQueue
			if !ok {
				return nil
			}
			held[0] = first
			count = 1
			if mode != relay.PacketSerial {
			collect:
				for count < len(held) {
					select {
					case p, ok := <-s.sendQueue:
						if !ok {
							break collect
						}
						held[count] = p
						count++
					default:
						break collect
					}
				}
			}
		}
		var scratch pool.Packet
		if mode == relay.PacketStream && count > 1 {
			scratch, _ = f.packetArena.Load().Borrow(pool.BufferSize)
		}
		checked, err := waitUDPPacketAt(s.ctx, f.policy, f.limited, held[0].payloadSize(), held[0].queuedAt+int64(DefaultUDPPacketMaxWait))
		if err != nil && !errors.Is(err, errUDPPacketExpired) {
			scratch.Release()
			return err
		}
		// A real batch may share this fresh check. Serial/limited fallback takes a
		// new check after each possibly blocking Write, rather than trusting batch time.
		eligible := 0
		for i := 0; i < count; i++ {
			p := held[i]
			if i > 0 && mode == relay.PacketSerial {
				held[eligible] = p
				eligible++
				continue
			}
			f.observePacketWait(p, checked)
			if checked >= p.queuedAt+int64(DefaultUDPPacketMaxWait) || (i == 0 && errors.Is(err, errUDPPacketExpired)) {
				f.expiredDrops.Add(1)
				s.queueSlots.Release()
				p.packet.Release()
				continue
			}
			held[eligible] = p
			eligible++
		}
		count = eligible
		if count == 0 {
			scratch.Release()
			continue
		}
		nbytes, npack := 0, 0
		for npack < count {
			b := held[npack].packet.Bytes()
			if npack > 0 && (nbytes+len(b) > relay.PacketBatchPayload || nbytes+len(b)+2*(npack+1) > relay.PacketBatchFrame) {
				break
			}
			nbytes += len(b)
			payloads[npack] = b
			npack++
		}
		if mode == relay.PacketSerial || len(payloads[0]) > relay.PacketBatchPayload {
			npack = 1
		}
		batch := mode != relay.PacketSerial && npack > 1
		if batch && mode == relay.PacketStream && scratch.Bytes() == nil {
			batch = false
			npack = 1
		}
		// No blocking work occurs between the final freshness check and submission.
		for i := 0; i < npack; i++ {
			if diagnostics.Enabled.Load() {
				diagnostics.Peak(&f.forwardWaitMaxNS, checked-held[i].queuedAt)
			}
		}
		complete := 0
		if batch {
			complete, err = writer.WritePacketBatch(payloads[:npack], scratch.Bytes())
			if diagnostics.Enabled.Load() {
				f.batchWrites.Add(1)
				f.batchPackets.Add(uint64(npack))
			}
		} else {
			var n int
			n, err = sender.Write(payloads[0])
			if err == nil && n == len(payloads[0]) {
				complete = 1
			} else if err == nil {
				err = io.ErrShortWrite
			}
		}
		scratch.Release()
		if complete < 0 || complete > npack {
			return errors.New("invalid packet batch prefix")
		}
		var bytes uint64
		for i := 0; i < complete; i++ {
			bytes += uint64(held[i].payloadSize())
		}
		f.forwardedPackets.Add(uint64(complete))
		if diagnostics.Enabled.Load() {
			f.forwardedBytes.Add(bytes)
		}
		if bytes > 0 && onTraffic != nil {
			onTraffic(f.ruleID, bytes)
		}
		consumed := complete
		if err != nil {
			consumed = npack
		}
		for i := 0; i < consumed; i++ {
			s.queueSlots.Release()
			held[i].packet.Release()
		}
		copy(held[:], held[consumed:count])
		count -= consumed
		if err != nil {
			return err
		}
		if complete == 0 {
			return io.ErrShortWrite
		}

	}
}
