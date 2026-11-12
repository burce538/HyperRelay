package forwarder

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestTC01TCPWriteReceiptCountsPartialFailure(t *testing.T) {
	for _, speed := range []int64{0, 1024} {
		ctx, cancel := context.WithCancel(context.Background())
		var charged uint64
		want := errors.New("partial write")
		c := newTCPRelayConn(ctx, billingWriteConn{n: 7, err: want}, NewRulePolicy(0, 0, speed, nil), func(n uint64) { charged += n })
		n, err := c.Write(make([]byte, 11))
		cancel()
		if n != 7 || !errors.Is(err, want) || charged != 7 {
			t.Fatalf("speed=%d write=%d %v charged=%d", speed, n, err, charged)
		}
	}
}

func TestTC01ParentBandwidthCannotUseUnlimitedPath(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, parentLimited := range []bool{false, true} {
		parent := NewUserPolicy(0, 0, 0, DefaultUserUDPBufferBytes)
		if parentLimited {
			parent = NewUserPolicy(0, 0, 1, DefaultUserUDPBufferBytes)
		}
		child := NewRulePolicy(0, 0, 0, parent)
		var charged uint64
		wrapped := newTCPRelayConn(ctx, left, child, func(n uint64) { charged += n })
		if !parentLimited {
			if _, ok := wrapped.(*tcpWriteMeter); !ok {
				t.Fatal("unlimited generation added an unnecessary policy wrapper")
			}
			continue
		}
		if _, err := wrapped.Write([]byte("limited")); !errors.Is(err, context.Canceled) {
			t.Fatalf("parent bandwidth cancellation bypassed: %v", err)
		}
		if charged != 0 {
			t.Fatalf("canceled write was charged %d bytes", charged)
		}
	}
}
