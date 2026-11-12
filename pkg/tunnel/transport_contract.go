package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"hyperrelay/pkg/relay"
	"time"
)

// StreamOpener preserves the concrete stream and its optional copy/half-close
// capabilities. The establishment context ends after opening, not after relay.
type StreamOpener interface {
	OpenStreamContext(context.Context, string, int) (net.Conn, error)
}

type PacketOpener interface {
	OpenPacketChannelContext(context.Context, string, int) (PacketChannel, error)
}

// PhysicalSession belongs to the pool. Closing a logical channel must not close
// this object; shared clients remain subject to their existing reference lease.
type PhysicalSession interface {
	Session
	OpenStreamContext(context.Context) (net.Conn, error)
}

type PacketMode string

const (
	PacketReliableStream       PacketMode = "reliable-stream"
	PacketDatagramWithFallback PacketMode = "datagram-with-stream-fallback"
	legacyMaxPacketSize                   = 65535
)

var ErrPacketTooLarge = errors.New("packet exceeds logical framing limit")

type PacketCapabilities struct {
	Mode PacketMode
	// MaxMessageSize is the logical framing limit, not the native path MTU.
	MaxMessageSize int
	// Legacy Read silently truncates. Require a full-size destination before
	// consuming anything, until a future implementation can inspect frame size.
	ReceiveBufferSize int
}

// PacketChannel sends/receives one complete logical message per call. A
// successful send confirms local acceptance, never remote delivery. Calls retain
// no caller buffer after returning. Close interrupts the channel's blocked I/O.
// A failed/partial send is an error for the owner to retire under its policy.
type PacketChannel interface {
	ReadPacket([]byte) (int, error)
	WritePacket([]byte) (int, error)
	Capabilities() PacketCapabilities
	LocalAddr() net.Addr
	RemoteAddr() net.Addr
	SetDeadline(time.Time) error
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	io.Closer
}

// Transport separates byte streams from packets without changing the existing
// Client or its wire format. Its Close retains the original client ownership:
// borrowed shared clients must still be released via their manager lease.
type Transport interface {
	StreamOpener
	PacketOpener
	io.Closer
}

type legacyTransport struct{ client Client }

func AdaptLegacyClient(client Client) (Transport, error) {
	if client == nil {
		return nil, errors.New("nil tunnel client")
	}
	return &legacyTransport{client: client}, nil
}

func (t *legacyTransport) OpenStreamContext(ctx context.Context, host string, port int) (net.Conn, error) {
	return t.client.OpenStreamContext(ctx, host, port)
}

func (t *legacyTransport) OpenPacketChannelContext(ctx context.Context, host string, port int) (PacketChannel, error) {
	conn, err := t.client.OpenPacketStreamContext(ctx, host, port)
	if err != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, err
	}
	channel, err := adaptLegacyPacket(conn)
	if err != nil && conn != nil {
		_ = conn.Close()
	}
	return channel, err
}

func (t *legacyTransport) Close() error { return t.client.Close() }

type legacyPacketChannel struct {
	conn         net.Conn
	capabilities PacketCapabilities
}

func adaptLegacyPacket(conn net.Conn) (PacketChannel, error) {
	base := conn
	// Inspect capability only. Actual I/O keeps the observation wrapper, so
	// payload statistics are neither bypassed nor counted a second time.
	for {
		switch wrapped := base.(type) {
		case *observedConn:
			base = wrapped.Conn
		case *poolChannel:
			base = wrapped.Conn
		default:
			goto capability
		}
	}
capability:
	var mode PacketMode
	switch base.(type) {
	case *FramedPacketConn:
		mode = PacketReliableStream
	case *QuicDatagramConn:
		mode = PacketDatagramWithFallback
	default:
		return nil, errors.ErrUnsupported
	}
	return &legacyPacketChannel{conn: conn, capabilities: PacketCapabilities{Mode: mode, MaxMessageSize: legacyMaxPacketSize, ReceiveBufferSize: legacyMaxPacketSize}}, nil
}

func (c *legacyPacketChannel) ReadPacket(b []byte) (int, error) {
	if len(b) < c.capabilities.ReceiveBufferSize {
		return 0, io.ErrShortBuffer
	}
	return c.conn.Read(b)
}

func (c *legacyPacketChannel) WritePacket(b []byte) (int, error) {
	if len(b) > c.capabilities.MaxMessageSize {
		return 0, ErrPacketTooLarge
	}
	n, err := c.conn.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	return n, err
}

func (c *legacyPacketChannel) Capabilities() PacketCapabilities   { return c.capabilities }
func (c *legacyPacketChannel) LocalAddr() net.Addr                { return c.conn.LocalAddr() }
func (c *legacyPacketChannel) RemoteAddr() net.Addr               { return c.conn.RemoteAddr() }
func (c *legacyPacketChannel) SetDeadline(t time.Time) error      { return c.conn.SetDeadline(t) }
func (c *legacyPacketChannel) SetReadDeadline(t time.Time) error  { return c.conn.SetReadDeadline(t) }
func (c *legacyPacketChannel) SetWriteDeadline(t time.Time) error { return c.conn.SetWriteDeadline(t) }
func (c *legacyPacketChannel) Close() error                       { return c.conn.Close() }

var (
	_ StreamOpener    = (*MultiSessionPool)(nil)
	_ PhysicalSession = (*SmuxSessionWrapper)(nil)
	_ PhysicalSession = (*QuicSessionWrapper)(nil)
	_ Transport       = (*legacyTransport)(nil)
	_ PacketChannel   = (*legacyPacketChannel)(nil)
)

// PacketConn adapts a complete-message channel for the existing PacketEngine
// dial boundary. It deliberately exposes no byte-stream half-close/copy methods.
func PacketConn(channel PacketChannel) net.Conn { return &packetChannelConn{PacketChannel: channel} }

type packetChannelConn struct{ PacketChannel }

func (c *packetChannelConn) PacketBatchMode() relay.PacketBatchMode {
	if p, ok := c.PacketChannel.(*legacyPacketChannel); ok {
		_, mode := relay.BatchWriter(p.conn)
		return mode
	}
	return relay.PacketSerial
}
func (c *packetChannelConn) WritePacketBatch(packets [][]byte, scratch []byte) (int, error) {
	p, ok := c.PacketChannel.(*legacyPacketChannel)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	for _, b := range packets {
		if len(b) > p.capabilities.MaxMessageSize {
			return 0, ErrPacketTooLarge
		}
	}
	w, m := relay.BatchWriter(p.conn)
	if m == relay.PacketSerial {
		return 0, errors.ErrUnsupported
	}
	return w.WritePacketBatch(packets, scratch)
}

func (c *packetChannelConn) Read(b []byte) (int, error)  { return c.ReadPacket(b) }
func (c *packetChannelConn) Write(b []byte) (int, error) { return c.WritePacket(b) }

func (c *packetChannelConn) BorrowIO() (net.Conn, func(), error) {
	// Only the known legacy adapter can forward a lifetime pin. Preserve its
	// complete-message/short-buffer/oversize checks and capability snapshot.
	channel, ok := c.PacketChannel.(*legacyPacketChannel)
	if !ok {
		return c, func() {}, nil
	}
	conn, release, err := relay.BorrowIO(channel.conn)
	if err != nil {
		return nil, nil, err
	}
	return PacketConn(&legacyPacketChannel{conn: conn, capabilities: channel.capabilities}), release, nil
}
