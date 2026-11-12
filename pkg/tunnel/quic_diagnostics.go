package tunnel

import (
	"errors"
	"sync/atomic"

	"github.com/quic-go/quic-go"
	"hyperrelay/pkg/diagnostics"
)

var quicCounters struct {
	datagramSizes, fallbackSizes                                                               [4]atomic.Uint64
	datagramSent, datagramReceived, datagramBytes                                              atomic.Uint64
	fallbackSent, fallbackReceived, fallbackBytes, fallbackSize, fallbackOther, fallbackErrors atomic.Uint64
	channelInitFailures, streamOnlyChannels, receiveDrops, unknownChannels, targetWriteErrors  atomic.Uint64
}

func packetSizeBucket(size int) int {
	if size <= 255 {
		return 0
	}
	if size <= 1200 {
		return 1
	}
	if size <= 2000 {
		return 2
	}
	return 3
}

func recordDatagramSend(err error, size int) {
	if diagnostics.Enabled.Load() && err == nil {
		quicCounters.datagramSent.Add(1)
		quicCounters.datagramBytes.Add(uint64(size))
		quicCounters.datagramSizes[packetSizeBucket(size)].Add(1)
	}
}
func recordFallbackReason(err error) {
	if !diagnostics.Enabled.Load() {
		return
	}
	var large *quic.DatagramTooLargeError
	if errors.As(err, &large) {
		quicCounters.fallbackSize.Add(1)
	} else {
		quicCounters.fallbackOther.Add(1)
	}
}
func recordFallbackResult(size int, err error) {
	if !diagnostics.Enabled.Load() {
		return
	}
	if err != nil {
		quicCounters.fallbackErrors.Add(1)
	} else {
		quicCounters.fallbackSent.Add(1)
		quicCounters.fallbackBytes.Add(uint64(size))
		quicCounters.fallbackSizes[packetSizeBucket(size)].Add(1)
	}
}
func QUICDiagnostics() diagnostics.QUICStats {
	c := &quicCounters
	result := diagnostics.QUICStats{DatagramSent: c.datagramSent.Load(), DatagramReceived: c.datagramReceived.Load(), DatagramBytes: c.datagramBytes.Load(),
		FallbackSent: c.fallbackSent.Load(), FallbackReceived: c.fallbackReceived.Load(), FallbackBytes: c.fallbackBytes.Load(), FallbackSize: c.fallbackSize.Load(), FallbackOther: c.fallbackOther.Load(), FallbackErrors: c.fallbackErrors.Load(),
		ChannelInitFailures: c.channelInitFailures.Load(), StreamOnlyChannels: c.streamOnlyChannels.Load(), ReceiveDrops: c.receiveDrops.Load(), UnknownChannels: c.unknownChannels.Load(), TargetWriteErrors: c.targetWriteErrors.Load(), ReceiveBufferBytes: datagramReceiveBudget.Used(), ReceivePeakBytes: datagramReceiveBudget.Peak()}
	for i := range result.DatagramSizes {
		result.DatagramSizes[i] = c.datagramSizes[i].Load()
		result.FallbackSizes[i] = c.fallbackSizes[i].Load()
	}
	return result
}
func QUICReceiveBudget() (used, peak, limit int64, denied uint64) {
	return datagramReceiveBudget.Used(), datagramReceiveBudget.Peak(), datagramReceiveBudget.Limit(), datagramReceiveBudget.Denied()
}
