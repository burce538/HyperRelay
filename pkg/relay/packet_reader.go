package relay

import (
	"net"
	"hyperrelay/pkg/pool"
)

// Visit ready native packets without merging message boundaries. The callback
// borrows each view only until return; blocked writes keep all storage charged.
func VisitPackets(source net.Conn, visit func([]byte) error) error {
	reader, ok := BatchReader(source)
	if !ok {
		buf := pool.GetBuffer()
		defer pool.PutBuffer(buf)
		for {
			n, e := source.Read(*buf)
			if e != nil {
				return e
			}
			if e = visit((*buf)[:n]); e != nil {
				return e
			}
		}
	}
	defer reader.ReleasePacketBatch()
	for {
		messages, e := reader.ReadPacketBatch()
		if e != nil {
			return e
		}
		for _, m := range messages {
			if e = visit(m.Data); e != nil {
				return e
			}
		}
		reader.ReleasePacketBatch()
	}
}
