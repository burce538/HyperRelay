package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type contractClient struct{ stream, packet net.Conn }

func (c *contractClient) OpenStream(string, int) (net.Conn, error) { return c.stream, nil }
func (c *contractClient) OpenStreamContext(context.Context, string, int) (net.Conn, error) {
	return c.stream, nil
}
func (c *contractClient) OpenPacketStream(string, int) (net.Conn, error) { return c.packet, nil }
func (c *contractClient) OpenPacketStreamContext(context.Context, string, int) (net.Conn, error) {
	return c.packet, nil
}
func (c *contractClient) Close() error { return nil }

func TestTransportContractStreamKeepsConcreteIdentity(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	adapter, err := AdaptLegacyClient(&contractClient{stream: a})
	if err != nil {
		t.Fatal(err)
	}
	got, err := adapter.OpenStreamContext(context.Background(), "localhost", 1)
	if err != nil || got != a {
		t.Fatalf("stream wrapped or changed: %v", err)
	}
	if _, err := AdaptLegacyClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
}

func TestTransportContractUnknownPacketDoesNotPretendToFrame(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	adapter, _ := AdaptLegacyClient(&contractClient{packet: a})
	if _, err := adapter.OpenPacketChannelContext(context.Background(), "localhost", 1); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("unknown stream accepted as packets: %v", err)
	}
	if _, err := b.Write([]byte("x")); err == nil {
		t.Fatal("rejected owned channel was not closed")
	}
}

func TestTransportContractFullMessageAndObservation(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	stats := &slotCounters{}
	channel, err := adaptLegacyPacket(&observedConn{Conn: NewFramedPacketConn(a), stats: stats})
	if err != nil {
		t.Fatal(err)
	}
	_ = channel.SetDeadline(time.Now().Add(2 * time.Second))
	if channel.Capabilities().Mode != PacketReliableStream {
		t.Fatal("wrong framing mode")
	}
	if _, err := channel.ReadPacket(make([]byte, 4)); !errors.Is(err, io.ErrShortBuffer) {
		t.Fatalf("small buffer consumed/truncated a message: %v", err)
	}
	if stats.readBytes.Load() != 0 {
		t.Fatal("rejected read was counted")
	}
	peer := NewFramedPacketConn(b)
	done := make(chan error, 1)
	go func() {
		for _, n := range []int{0, 1, 1400, 60000, 65535} {
			_, err := peer.Write(bytes.Repeat([]byte{byte(n)}, n))
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	buffer := make([]byte, legacyMaxPacketSize)
	total := 0
	for _, size := range []int{0, 1, 1400, 60000, 65535} {
		n, err := channel.ReadPacket(buffer)
		if err != nil || n != size || !bytes.Equal(buffer[:n], bytes.Repeat([]byte{byte(size)}, size)) {
			t.Fatalf("packet size %d: n=%d err=%v", size, n, err)
		}
		total += n
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if stats.readBytes.Load() != uint64(total) {
		t.Fatal("payload observation lost or counted twice")
	}
	if _, err := channel.WritePacket(make([]byte, 65536)); !errors.Is(err, ErrPacketTooLarge) {
		t.Fatal("oversize message accepted")
	}
	if stats.writeBytes.Load() != 0 {
		t.Fatal("rejected send counted as accepted payload")
	}
}

type contractShortWriter struct{ net.Conn }

func (contractShortWriter) Write([]byte) (int, error) { return 3, nil }

func TestTransportContractPartialWriteIsNotPacketSuccess(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	channel, _ := adaptLegacyPacket(NewFramedPacketConn(contractShortWriter{a}))
	n, err := channel.WritePacket([]byte("hello"))
	if n != 1 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("partial packet reported successful: n=%d err=%v", n, err)
	}
}

func TestTransportContractCloseWakesBlockedPacket(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	channel, _ := adaptLegacyPacket(NewFramedPacketConn(a))
	done := make(chan error, 1)
	go func() { _, err := channel.WritePacket([]byte("blocked")); done <- err }()
	_ = b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := io.ReadFull(b, make([]byte, 1)); err != nil {
		t.Fatal("sender did not begin its frame", err)
	}
	_ = channel.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("blocked send succeeded after close")
		}
	case <-time.After(time.Second):
		t.Fatal("close left packet sender behind")
	}
}

func TestTransportContractAuthenticatedFourProtocols(t *testing.T) {
	echo, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := echo.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteToUDP(buf[:n], addr)
		}
	}()
	tlsServer := testTLSServer(t, 0)
	if err := tlsServer.Start(); err != nil {
		t.Fatal(err)
	}
	quicServer := testQUICServer(t, 0, nil)
	if err := quicServer.Start(); err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []string{"tls_simple", "http", "ws", "quic"} {
		t.Run(protocol, func(t *testing.T) {
			address := tlsServer.listener.Addr().String()
			if protocol == "quic" {
				address = quicServer.listener.Addr().String()
			}
			client, err := testNewClient(t, protocol, address, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			transport, err := AdaptLegacyClient(client)
			if err != nil {
				t.Fatal(err)
			}
			port := echo.LocalAddr().(*net.UDPAddr).Port
			channel, err := transport.OpenPacketChannelContext(context.Background(), "127.0.0.1", port)
			if err != nil {
				t.Fatal(err)
			}
			defer channel.Close()
			if protocol != "quic" && channel.Capabilities().Mode != PacketReliableStream {
				t.Fatal("wrong stream mode")
			}
			if protocol == "quic" && channel.Capabilities().Mode != PacketDatagramWithFallback {
				t.Fatal("native capability hidden")
			}
			_ = channel.SetDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, channel.Capabilities().ReceiveBufferSize)
			for _, size := range []int{0, 1, 1400, 60000} {
				payload := bytes.Repeat([]byte{byte(size)}, size)
				n, err := channel.WritePacket(payload)
				if err != nil || n != size {
					t.Fatalf("send %d: %d %v", size, n, err)
				}
				n, err = channel.ReadPacket(buf)
				if err != nil || !bytes.Equal(payload, buf[:n]) {
					t.Fatalf("receive %d: %d %v", size, n, err)
				}
			}
			other, err := transport.OpenPacketChannelContext(context.Background(), "127.0.0.1", port)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			_ = other.SetDeadline(time.Now().Add(3 * time.Second))
			_ = channel.Close()
			if _, err := other.WritePacket([]byte("peer")); err != nil {
				t.Fatal(err)
			}
			n, err := other.ReadPacket(buf)
			if err != nil || string(buf[:n]) != "peer" {
				t.Fatal("closing a channel killed shared peer", err)
			}
		})
	}
}
