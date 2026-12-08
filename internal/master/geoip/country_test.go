package geoip

import (
	"net/netip"
	"testing"
)

func TestBundledCountryDatabase(t *testing.T) {
	db := database()
	if db == nil {
		t.Fatal("bundled country database did not load")
	}
	if err := db.Verify(); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]string{"8.8.8.8": "US", "2001:4860:4860::8888": "CA"} {
		if got := Country(netip.MustParseAddr(address)); got != want {
			t.Errorf("lookup for %s = %q, want %s", address, got, want)
		}
	}
}
