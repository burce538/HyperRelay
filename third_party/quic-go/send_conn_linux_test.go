package quic

import (
	"errors"
	"net"
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/quic-go/quic-go/internal/protocol"
	"github.com/quic-go/quic-go/internal/utils"
)

type gsoTestPacket struct {
	size    int
	gsoSize uint16
	ecn     protocol.ECN
}

type gsoTestConn struct {
	rawConn
	writes []gsoTestPacket
	err    error
}

func (c *gsoTestConn) WritePacket(p []byte, _ net.Addr, _ []byte, gsoSize uint16, ecn protocol.ECN) (int, error) {
	c.writes = append(c.writes, gsoTestPacket{len(p), gsoSize, ecn})
	if err := c.err; err != nil {
		c.err = nil
		return 0, err
	}
	return len(p), nil
}

func (c *gsoTestConn) capabilities() connCapabilities { return connCapabilities{GSO: true} }

func TestSendConnGSOOnlyForMultipleSegments(t *testing.T) {
	raw := &gsoTestConn{}
	conn := &sconn{rawConn: raw, logger: utils.DefaultLogger}
	conn.remoteAddrInfo.Store(&remoteAddrInfo{})
	const ecn = protocol.ECT0
	for _, size := range []int{3, 4, 9} {
		if err := conn.Write(make([]byte, size), 4, ecn); err != nil {
			t.Fatal(err)
		}
	}
	if want := []gsoTestPacket{{3, 0, ecn}, {4, 0, ecn}, {9, 4, ecn}}; !slices.Equal(raw.writes, want) {
		t.Fatalf("writes = %v, want %v", raw.writes, want)
	}
}

func TestSendConnGSOFallbackRequiresSegmentedWrite(t *testing.T) {
	sendErr := os.NewSyscallError("sendmsg", syscall.EIO)
	raw := &gsoTestConn{err: sendErr}
	conn := &sconn{rawConn: raw, logger: utils.DefaultLogger}
	conn.remoteAddrInfo.Store(&remoteAddrInfo{})
	const ecn = protocol.ECT0
	if err := conn.Write(make([]byte, 4), 4, ecn); !errors.Is(err, sendErr) || !conn.capabilities().GSO {
		t.Fatalf("single segment: error = %v, GSO = %t", err, conn.capabilities().GSO)
	}
	raw.err = sendErr
	if err := conn.Write(make([]byte, 9), 4, ecn); err != nil || conn.capabilities().GSO {
		t.Fatalf("multiple segments: error = %v, GSO = %t", err, conn.capabilities().GSO)
	}
	if want := []gsoTestPacket{{4, 0, ecn}, {9, 4, ecn}, {4, 0, ecn}, {4, 0, ecn}, {1, 0, ecn}}; !slices.Equal(raw.writes, want) {
		t.Fatalf("writes = %v, want %v", raw.writes, want)
	}
}
