package tunnel

import (
	"encoding/binary"
	"io"
	"net"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/relay"
)

// Submit complete frames already present in the original 66 KiB buffer.
// Never wait to fill a batch; retain an incomplete tail for the next read.
func copyFramesToPackets(stream net.Conn, target net.Conn) error {
	storage := pool.GetBuffer()
	defer pool.PutBuffer(storage)
	buf := *storage
	used := 0
	var readErr error
	var packets [relay.PacketBatchSize][]byte
	writer, mode := relay.BatchWriter(target)
	for {
		offset, count := 0, 0
		for count < len(packets) && used-offset >= 2 {
			size := int(binary.BigEndian.Uint16(buf[offset:]))
			if used-offset < 2+size {
				break
			}
			packets[count] = buf[offset+2 : offset+2+size]
			offset += 2 + size
			count++
		}
		if count > 0 {
			for first := 0; first < count; {
				if mode == relay.PacketNative && count-first > 1 {
					n, e := writer.WritePacketBatch(packets[first:count], nil)
					if e != nil {
						return e
					}
					if n <= 0 || n > count-first {
						return io.ErrShortWrite
					}
					first += n
				} else {
					n, e := target.Write(packets[first])
					if e != nil {
						return e
					}
					if n != len(packets[first]) {
						return io.ErrShortWrite
					}
					first++
				}
			}
			copy(buf, buf[offset:used])
			used -= offset
			continue
		}
		if readErr != nil {
			if used != 0 {
				return io.ErrUnexpectedEOF
			}
			return readErr
		}
		n, e := stream.Read(buf[used:])
		used += n
		readErr = e
		if n == 0 && e == nil {
			return io.ErrNoProgress
		}
	}
}

func copyPacketsToFrames(source net.Conn, framed *FramedPacketConn) error {
	reader, batched := relay.BatchReader(source)
	if !batched {
		storage := pool.GetBuffer()
		defer pool.PutBuffer(storage)
		for {
			n, e := source.Read(*storage)
			if e != nil {
				return e
			}
			if _, e = framed.Write((*storage)[:n]); e != nil {
				return e
			}
		}
	}
	var packets [relay.PacketBatchSize][]byte
	defer reader.ReleasePacketBatch()
	for {
		messages, e := reader.ReadPacketBatch()
		if e != nil {
			return e
		}
		var scratch pool.Packet
		if len(messages) > 1 {
			scratch, _ = pool.BorrowPacket(pool.BufferSize, pool.UDPProcessBudget)
		}
		for first := 0; first < len(messages); {
			count, bytes := 0, 0
			for first+count < len(messages) {
				p := messages[first+count].Data
				if bytes+len(p) > relay.PacketBatchPayload {
					break
				}
				packets[count] = p
				bytes += len(p)
				count++
			}
			if count > 1 && scratch.Bytes() != nil {
				n, err := framed.WritePacketBatch(packets[:count], scratch.Bytes())
				if err != nil {
					scratch.Release()
					return err
				}
				if n != count {
					scratch.Release()
					return io.ErrShortWrite
				}
				first += count
			} else {
				if _, err := framed.Write(messages[first].Data); err != nil {
					scratch.Release()
					return err
				}
				first++
			}
		}
		scratch.Release()
		reader.ReleasePacketBatch()
	}
}
