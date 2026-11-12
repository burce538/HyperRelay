package forwarder

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strings"

	"hyperrelay/pkg/resource"
)

// Peer keys are internal admission identities, never diagnostics/log labels.
func PendingPeerForRoute(tunnelAddr, kind, link string) string {
	if tunnelAddr != "" {
		return resource.EndpointPendingPeer("tunnel", tunnelAddr)
	}
	family, e := OutboundFamily(kind, link)
	if e != nil || family == "direct" {
		return ""
	}
	u, e := url.Parse(strings.TrimSpace(link))
	if e == nil && u.Hostname() != "" {
		port := u.Port()
		if port == "" {
			switch strings.ToLower(u.Scheme) {
			case "http":
				port = "80"
			case "https":
				port = "443"
			case "socks", "socks5":
				port = "1080"
			}
		}
		if port != "" {
			return resource.EndpointPendingPeer("proxy", net.JoinHostPort(u.Hostname(), port))
		}
	}
	// Opaque legacy URIs are grouped by configuration, without retaining or
	// exporting secret text; cross-credential endpoint aggregation is not implied.
	digest := sha256.Sum256([]byte(link))
	return "proxy-config:" + hex.EncodeToString(digest[:])
}
func (f *TCPForwarder) SetPendingPeer(peer string) error {
	f.StreamEngine.mu.Lock()
	defer f.StreamEngine.mu.Unlock()
	if f.listener != nil || f.started.Load() || f.closed.Load() {
		return fmt.Errorf("pending peer must be set before Start")
	}
	f.pendingPeer = peer
	return nil
}
func (f *UDPForwarder) SetPendingPeer(peer string) error {
	f.PacketEngine.packetGate.Lock()
	defer f.PacketEngine.packetGate.Unlock()
	if f.listener != nil || f.started.Load() || f.closed.Load() {
		return fmt.Errorf("pending peer must be set before Start")
	}
	f.pendingPeer = peer
	return nil
}
