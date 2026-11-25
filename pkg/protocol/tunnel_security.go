package protocol

type TunnelGrant struct {
	Scope     uint     `json:"scope"`
	Peer      string   `json:"peer"`
	Protocol  string   `json:"protocol"`
	Targets   []string `json:"targets"`
	Relay     bool     `json:"relay,omitempty"`
	ExpiresAt int64    `json:"expires_at,omitempty"`
}
type TunnelPolicy struct {
	PendingGrants []TunnelGrant `json:"pending_grants,omitempty"`
	Pending       bool          `json:"pending,omitempty"`
	LeaseUntil    int64         `json:"lease_until"`
	Grants        []TunnelGrant `json:"grants"`
}
type TunnelStatus struct {
	PendingGrants int    `json:"pending_grants"`
	GrantCount    int    `json:"grant_count"`
	ActiveTargets int    `json:"active_targets"`
	Ready         bool   `json:"ready"`
	Fingerprint   string `json:"fingerprint"`
	LeaseUntil    int64  `json:"lease_until"`
	Error         string `json:"error,omitempty"`
}
