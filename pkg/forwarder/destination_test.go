package forwarder

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

func TestDestinationPolicyLocalPortException(t *testing.T) {
	ctx := context.Background()
	protected := ProtectedDestinations{
		Master: []netip.Addr{netip.MustParseAddr("23.27.48.198")},
		Local:  []netip.Addr{netip.MustParseAddr("61.15.36.73")},
	}

	defaultPolicy, err := NewDestinationPolicy("", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := defaultPolicy.ResolveProtected(ctx, "61.15.36.73", 1445, protected); !errors.Is(err, ErrDestinationDenied) {
		t.Fatalf("expected default policy to deny local NIC target, got %v", err)
	}

	cidrOnlyPolicy, err := NewDestinationPolicy("61.15.36.73/32", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cidrOnlyPolicy.ResolveProtected(ctx, "61.15.36.73", 1445, protected); !errors.Is(err, ErrDestinationDenied) {
		t.Fatalf("expected CIDR-only allowlist to deny local NIC without explicit port, got %v", err)
	}

	scopedPolicy, err := NewDestinationPolicy("61.15.36.73/32@1445,23.27.48.198/32@18888,127.0.0.1/32@1445,169.254.169.254/32@80", "")
	if err != nil {
		t.Fatal(err)
	}
	addrs, err := scopedPolicy.ResolveProtected(ctx, "61.15.36.73", 1445, protected)
	if err != nil || len(addrs) != 1 || addrs[0].String() != "61.15.36.73" {
		t.Fatalf("expected explicit port exception on local NIC to be allowed, got addrs=%v err=%v", addrs, err)
	}
	for _, tc := range []struct {
		host string
		port uint16
	}{
		{"61.15.36.73", 0},
		{"61.15.36.73", 22},
		{"61.15.36.73", 28888},
		{"23.27.48.198", 18888},
		{"127.0.0.1", 1445},
		{"169.254.169.254", 80},
	} {
		if _, err := scopedPolicy.ResolveProtected(ctx, tc.host, tc.port, protected); !errors.Is(err, ErrDestinationDenied) {
			t.Fatalf("expected %s:%d to remain denied, got %v", tc.host, tc.port, err)
		}
	}

	blockedPolicy, err := NewDestinationPolicy("61.15.36.73/32@1445", "61.15.36.73/32")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blockedPolicy.ResolveProtected(ctx, "61.15.36.73", 1445, protected); !errors.Is(err, ErrDestinationDenied) {
		t.Fatalf("expected blocklist to override allowlist, got %v", err)
	}

	if _, err := scopedPolicy.Resolve(ctx, "61.15.36.73", 1445, protected.Local); !errors.Is(err, ErrDestinationDenied) {
		t.Fatalf("expected legacy Resolve to keep flat protected list denied, got %v", err)
	}
}
