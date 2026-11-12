package forwarder

import (
	"context"
	"time"
)

// Only differences from this monotonic origin are stored in packet/session state.
// UTC timestamps used outside the data path retain their existing format.
var packetClockOrigin = time.Now()

func packetNow() int64              { return int64(time.Since(packetClockOrigin)) }
func packetStamp(t time.Time) int64 { return int64(t.Sub(packetClockOrigin)) }
func packetTime(t int64) time.Time  { return packetClockOrigin.Add(time.Duration(t)) }
func hasPacketLimit(p *RulePolicy) bool {
	for ; p != nil; p = p.parent {
		if p.bandwidth != nil {
			return true
		}
	}
	return false
}
func waitUDPPacketAt(ctx context.Context, p *RulePolicy, limited bool, size int, deadline int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	checked := packetNow()
	if checked >= deadline {
		return checked, errUDPPacketExpired
	}
	if limited {
		bounded, cancel := context.WithDeadline(ctx, packetTime(deadline))
		err := p.WaitN(bounded, size)
		cancel()
		if err != nil {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return 0, errUDPPacketExpired
		}
		checked = packetNow()
		if checked >= deadline {
			return checked, errUDPPacketExpired
		}
	}
	return checked, ctx.Err()
}
