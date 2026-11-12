package forwarder

import (
	"encoding/hex"
	"net/netip"
	"testing"
)

func TestUDPProxyV2Header(t *testing.T) {
	const prefix = "0d0a0d0a000d0a515549540a21"
	for _, tc := range []struct{ src, dst, addressBlock string }{
		{"[::ffff:192.0.2.9]:1234", "198.51.100.3:5678", "12000cc0000209c633640304d2162e"},
		{"[2001:db8::1]:1234", "[2001:db8::2]:5678", "22002420010db800000000000000000000000120010db800000000000000000000000204d2162e"},
	} {
		var buffer [52]byte
		got := udpProxyV2Header(&buffer, netip.MustParseAddrPort(tc.src), netip.MustParseAddrPort(tc.dst))
		if encoded := hex.EncodeToString(got); encoded != prefix+tc.addressBlock {
			t.Fatalf("unexpected header for %s: %s", tc.src, encoded)
		}
	}
	var buffer [52]byte
	if got := udpProxyV2Header(&buffer, netip.MustParseAddrPort("192.0.2.9:1234"), netip.AddrPort{}); got != nil {
		t.Fatal("missing destination must not produce a header")
	}
}
