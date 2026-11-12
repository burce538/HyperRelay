package middleware

import "testing"

func TestVerifyPasswordSeparatesBcryptFromLegacyPlaintext(t *testing.T) {
	const password = "  exact password  "
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, input, stored string
		want                bool
	}{
		{"exact bcrypt password", password, hash, true},
		{"trimmed password", "exact password", hash, false},
		{"bcrypt hash as password", hash, hash, false},
		{"malformed bcrypt as password", "$2a$invalid", "$2a$invalid", false},
		{"legacy plaintext", "legacy-password", "legacy-password", true},
		{"wrong legacy plaintext", "wrong", "legacy-password", false},
		{"empty credential", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := VerifyPassword(tt.input, tt.stored); got != tt.want {
				t.Fatalf("VerifyPassword returned %t, want %t", got, tt.want)
			}
		})
	}
}
