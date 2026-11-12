package tunnel

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"hyperrelay/pkg/resource"
)

func TestRF05CanceledQUICDialNotifiesAdmittedPeer(t *testing.T) {
	owner := NewQUICTunnelServer(0, nil)
	defer owner.Close()
	owner.inbound = resource.NewInboundBudget(2, 2, 2)
	tlsConf, err := owner.security.Identity.TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	tlsConf.NextProtos = []string{QuicALPN}
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transport := &quic.Transport{Conn: socket, ConnContext: func(ctx context.Context, info *quic.ClientInfo) (context.Context, error) {
		admitted, err := owner.inboundContext(ctx, info)
		if err == nil {
			cancel()
		}
		return admitted, err
	}}
	defer transport.Close()
	l, err := transport.Listen(tlsConf, &quic.Config{EnableDatagrams: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := DialQUIC(ctx, socket.LocalAddr().String(), 0)
	if conn != nil {
		conn.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("dial did not cancel at peer admission", err)
	}
	end := time.Now().Add(time.Second)
	for owner.inbound.Stats().Transports != 0 && time.Now().Before(end) {
		time.Sleep(time.Millisecond)
	}
	if used := owner.inbound.Stats().Transports; used != 0 {
		t.Fatalf("canceled dial left admitted peer waiting for idle timeout: owners=%d", used)
	}
}

type quicExitDropConn struct {
	net.PacketConn
	drop atomic.Bool
}

func (c *quicExitDropConn) WriteTo(b []byte, a net.Addr) (int, error) {
	if c.drop.Load() {
		return len(b), nil
	}
	return c.PacketConn.WriteTo(b, a)
}

func TestRF05LostQUICCloseKeepsOwnerUntilProtocolTimeout(t *testing.T) {
	owner := NewQUICTunnelServer(0, nil)
	defer owner.Close()
	owner.inbound = resource.NewInboundBudget(2, 2, 2)
	tlsConf, err := owner.security.Identity.TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	tlsConf.NextProtos = []string{QuicALPN}
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	clientSocket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer clientSocket.Close()
	loss := &quicExitDropConn{PacketConn: clientSocket}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	transport := &quic.Transport{Conn: socket, ConnContext: func(ctx context.Context, info *quic.ClientInfo) (context.Context, error) {
		admitted, err := owner.inboundContext(ctx, info)
		if err == nil {
			context.AfterFunc(ctx, func() { ended <- context.Cause(ctx) })
			loss.drop.Store(true)
			cancel()
		}
		return admitted, err
	}}
	defer transport.Close()
	// Test-only shortened idle makes the loss boundary bounded to two seconds;
	// production 5s handshake / 30s connected idle settings are not changed.
	l, err := transport.Listen(tlsConf, &quic.Config{EnableDatagrams: true, HandshakeIdleTimeout: 800 * time.Millisecond, MaxIdleTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := quic.Dial(ctx, loss, socket.LocalAddr(), clientTLSConfig(ctx, QuicALPN), &quic.Config{EnableDatagrams: true})
	if conn != nil {
		conn.CloseWithError(0, "")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if owner.inbound.Stats().Transports != 1 {
		t.Fatal("blackholed peer owner returned early")
	}
	select {
	case err := <-ended:
		t.Fatal("peer ended before its timeout", err)
	case <-time.After(100 * time.Millisecond):
	}
	select {
	case err := <-ended:
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatal("not a real protocol timeout", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blackholed handshake owner did not time out")
	}
	end := time.Now().Add(time.Second)
	for owner.inbound.Stats().Transports != 0 && time.Now().Before(end) {
		time.Sleep(time.Millisecond)
	}
	if owner.inbound.Stats().Transports != 0 {
		t.Fatal("timeout did not actually reclaim peer owner")
	}
}
