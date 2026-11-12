package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

type OutboundPolicy struct {
	Type string `json:"type"`
	Link string `json:"link"`
}

// Fingerprints are control-channel data, never sent to ingress rules or public
// status: a digest of secret configuration must not become a password oracle.
func (p OutboundPolicy) Fingerprint() string {
	p.Type = strings.ToLower(strings.TrimSpace(p.Type))
	p.Link = strings.TrimSpace(p.Link)
	if strings.EqualFold(p.Link, "direct") {
		p.Link = ""
	}
	if p.Type == "" && p.Link == "" {
		p.Type = "direct"
	}
	b, _ := json.Marshal(p)
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

type OutboundStatus struct {
	Generation  uint64 `json:"generation"`
	Fingerprint string `json:"fingerprint"`
	Error       string `json:"error,omitempty"`
}
