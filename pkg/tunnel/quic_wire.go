package tunnel

import (
	"context"
	"net"

	"github.com/quic-go/quic-go"
)

type quicWireStream interface {
	net.Conn
	Context() context.Context
	CloseWrite() error
}

type quicWire interface {
	Context() context.Context
	LocalAddr() net.Addr
	RemoteAddr() net.Addr
	CloseWithError(quic.ApplicationErrorCode, string) error
	SupportsDatagrams() bool
	Open(context.Context) (quicWireStream, error)
	Accept(context.Context) (quicWireStream, error)
	// ReceiveDatagram transfers a standalone buffer to the caller.
	ReceiveDatagram(context.Context) ([]byte, error)
	SendDatagramPartsContext(context.Context, []byte, []byte) error
}

type nativeQUICWire struct{ *quic.Conn }

func (c nativeQUICWire) SupportsDatagrams() bool {
	state := c.Conn.ConnectionState()
	return state.SupportsDatagrams.Remote && state.SupportsDatagrams.Local
}

func (c nativeQUICWire) Open(ctx context.Context) (quicWireStream, error) {
	stream, err := c.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return NewQuicStreamConn(stream, c.LocalAddr(), c.RemoteAddr()), nil
}

func (c nativeQUICWire) Accept(ctx context.Context) (quicWireStream, error) {
	stream, err := c.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return NewQuicStreamConn(stream, c.LocalAddr(), c.RemoteAddr()), nil
}
