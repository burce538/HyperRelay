package tunnel

import (
	"context"
	"net"
	"hyperrelay/pkg/protocol"
	"strconv"
	"sync"
	"testing"
	"time"
)

var fixtureServers struct {
	sync.Mutex
	entries []*fixtureServer
}

type fixtureServer struct {
	tls      *TLSTunnelServer
	quic     *QUICTunnelServer
	security *ServerSecurity
}

func fixtureRegister(t *testing.T, entry *fixtureServer) {
	fixtureServers.Lock()
	fixtureServers.entries = append(fixtureServers.entries, entry)
	fixtureServers.Unlock()
	t.Cleanup(func() {
		fixtureServers.Lock()
		for i, current := range fixtureServers.entries {
			if current == entry {
				fixtureServers.entries = append(fixtureServers.entries[:i], fixtureServers.entries[i+1:]...)
				break
			}
		}
		fixtureServers.Unlock()
		if entry.tls != nil {
			entry.tls.Close()
		} else {
			entry.quic.Close()
		}
	})
}
func testTLSServer(t *testing.T, port int, dial ...func(string, string) (net.Conn, error)) *TLSTunnelServer {
	s := NewTLSTunnelServer(port, dial...)
	s.security.AllowPlaintext = true
	fixtureRegister(t, &fixtureServer{tls: s, security: s.security})
	return s
}
func testQUICServer(t *testing.T, port int, dial func(string, string) (net.Conn, error)) *QUICTunnelServer {
	s := NewQUICTunnelServer(port, dial)
	fixtureRegister(t, &fixtureServer{quic: s, security: s.security})
	return s
}

type fixtureClient struct {
	Client
	server  *ServerSecurity
	peer    string
	targets map[string]bool
	mu      sync.Mutex
}

func testNewClient(t *testing.T, proto, address string, size int) (Client, error) {
	t.Helper()
	host, port, _ := net.SplitHostPort(address)
	// A listener's wildcard address isn't a dial destination on Windows.
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		address = net.JoinHostPort("127.0.0.1", port)
	}
	var security *ServerSecurity
	fixtureServers.Lock()
	for _, entry := range fixtureServers.entries {
		var actual net.Addr
		if proto == "quic" && entry.quic != nil && entry.quic.listener != nil {
			actual = entry.quic.listener.Addr()
		}
		if proto != "quic" && entry.tls != nil && entry.tls.listener != nil {
			actual = entry.tls.listener.Addr()
		}
		if actual != nil {
			_, p, _ := net.SplitHostPort(actual.String())
			if p == port {
				security = entry.security
				break
			}
		}
	}
	fixtureServers.Unlock()
	if security == nil {
		return NewClient(proto, address, size)
	}
	identity := NewIdentity()
	client, e := NewClient(proto, address, size, &ClientSecurity{Identity: identity, Peer: security.Identity.PublicKey(), AllowPlaintext: true, DefaultScope: 1})
	if e != nil {
		return nil, e
	}
	return &fixtureClient{Client: client, server: security, peer: identity.PublicKey(), targets: make(map[string]bool)}, nil
}
func (c *fixtureClient) authorize(host string, port int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.targets[net.JoinHostPort(host, strconv.Itoa(port))] = true
	targets := make([]string, 0, len(c.targets))
	for target := range c.targets {
		targets = append(targets, target)
	}
	c.server.Apply(protocol.TunnelPolicy{LeaseUntil: time.Now().Add(time.Minute).Unix(), Grants: []protocol.TunnelGrant{{Scope: 1, Peer: c.peer, Protocol: "all", Targets: targets}}})
}
func (c *fixtureClient) OpenStream(h string, p int) (net.Conn, error) {
	return c.OpenStreamContext(context.Background(), h, p)
}
func (c *fixtureClient) OpenPacketStream(h string, p int) (net.Conn, error) {
	return c.OpenPacketStreamContext(context.Background(), h, p)
}
func (c *fixtureClient) OpenStreamContext(ctx context.Context, h string, p int) (net.Conn, error) {
	c.authorize(h, p)
	return c.Client.OpenStreamContext(ctx, h, p)
}
func (c *fixtureClient) OpenPacketStreamContext(ctx context.Context, h string, p int) (net.Conn, error) {
	c.authorize(h, p)
	return c.Client.OpenPacketStreamContext(ctx, h, p)
}
