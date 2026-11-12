package agent

import "testing"

func TestSecurityControlTrustBoundary(t *testing.T) {
	for _, item := range []struct {
		url          string
		trust, valid bool
	}{{"http://192.168.0.194:18888", false, false}, {"http://192.168.0.194:18888", true, true}, {"http://example.test", true, false}, {"https://example.test", false, true}, {"ftp://127.0.0.1", true, false}, {"https://user:secret@example.test", true, false}, {"https://example.test?token=secret", true, false}} {
		if e := validateControlTrust(item.url, item.trust); (e == nil) != item.valid {
			t.Fatal(item, e)
		}
	}
}
