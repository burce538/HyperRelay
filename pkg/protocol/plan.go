package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const (
	PlanSchema              = 1
	MaxControlBytes         = 2 << 20
	MaxNodeRules            = 4096
	MaxPlanGrants           = 16384
	MaxRuleTargets          = 64
	MaxPlanTargetRefs       = 65536
	MaxConfigBytes          = 64 << 10
	MaxConfigNameBytes      = 256
	UDPSourceBindCapability = "udp-source-bind-v1"
)

type PlanMetadata struct {
	Schema               int      `json:"schema"`
	Required             []string `json:"required"`
	Optional             []string `json:"optional,omitempty"`
	AuthorizationVersion int      `json:"authorization_version"`
	Session              string   `json:"session"`
	BootID               string   `json:"boot_id"`
	Digest               string   `json:"digest"`
}

// prepared means bounded static validation completed. Listener readiness is
// reported only by final applied/failed results, not by this preflight receipt.
type PlanReceipt struct {
	Session   string `json:"session"`
	Digest    string `json:"digest"`
	Phase     string `json:"phase"`
	ErrorCode string `json:"error_code,omitempty"`
}

func PlanCapabilities() []string {
	return []string{"rules-v1", "user-policy-v1", "outbound-policy-v1", "tunnel-auth-v1"}
}
func SupportsPlanCapabilities(caps []string) bool {
	if len(caps) > 8 {
		return false
	}
	seen := map[string]bool{}
	for _, cap := range caps {
		if len(cap) > 64 || seen[cap] {
			return false
		}
		seen[cap] = true
	}
	for _, cap := range PlanCapabilities() {
		if !seen[cap] {
			return false
		}
	}
	return true
}
func PlanDigest(p RuleSyncPayload) (string, error) {
	if p.Plan == nil {
		return "", errors.New("missing_plan")
	}
	meta := *p.Plan
	meta.Digest = ""
	p.Plan = &meta
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	if len(b) > MaxControlBytes {
		return "", errors.New("plan_size_limit")
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func SealPlan(p *RuleSyncPayload, session, boot string) error {
	p.Plan = &PlanMetadata{Schema: PlanSchema, Required: PlanCapabilities(), AuthorizationVersion: 1, Session: session, BootID: boot}
	digest, err := PlanDigest(*p)
	if err != nil {
		return err
	}
	p.Plan.Digest = digest
	return nil
}
func ValidatePlan(p RuleSyncPayload, session, boot string) error {
	m := p.Plan
	if m == nil || m.Schema != PlanSchema {
		return errors.New("unsupported_plan_schema")
	}
	if m.AuthorizationVersion != 1 {
		return errors.New("unsupported_authorization_version")
	}
	if len(session) != 32 || m.Session != session || m.BootID != boot {
		return errors.New("plan_binding_mismatch")
	}
	if !SupportsPlanCapabilities(m.Required) || len(m.Required) != len(PlanCapabilities()) {
		return errors.New("unsupported_required_capability")
	}
	if len(m.Optional) > 8 {
		return errors.New("plan_size_limit")
	}
	for _, cap := range m.Optional {
		if len(cap) > 64 {
			return errors.New("plan_size_limit")
		}
	}
	if err := ValidateRuleSyncShape(p); err != nil {
		return err
	}
	digest, err := PlanDigest(p)
	if err != nil {
		return err
	}
	if len(m.Digest) != 64 || m.Digest != digest {
		return errors.New("plan_digest_mismatch")
	}
	return nil
}

// This validates storage shape before policy application or listener creation.
// Individual route/listener failures still use per-rule application results.
func ValidateRuleSyncShape(p RuleSyncPayload) error {
	if err := ValidateRuleSyncStorage(p); err != nil {
		return err
	}
	ids := make(map[uint]bool, len(p.Rules))
	for _, r := range p.Rules {
		if r.ID == 0 || ids[r.ID] {
			return errors.New("duplicate_or_invalid_rule_id")
		}
		ids[r.ID] = true
	}
	return nil
}
func ValidateRuleSyncStorage(p RuleSyncPayload) error {
	limit := func() error { return errors.New("plan_size_limit") }
	if len(p.Rules) > MaxNodeRules {
		return limit()
	}
	refs := 0
	for _, r := range p.Rules {
		if len(r.Name) > 512 || len(r.Targets) > MaxRuleTargets || len(r.TunnelBackends) > 32 || len(r.TLSInbound) > 32 || len(r.TargetHost) > 512 || len(r.TunnelAddr) > 512 || len(r.TunnelEpoch) > 256 || len(r.TunnelPeerKey) > 128 || len(r.RouteError) > 256 || len(r.OutboundConfig) > MaxConfigBytes || len(r.Protocol) > 32 || len(r.TunnelType) > 64 || len(r.OutboundType) > 64 || len(r.DestPolicy) > 64 {
			return limit()
		}
		for _, tlsItem := range r.TLSInbound {
			if len(tlsItem.SNI) > 255 || len(tlsItem.ALPN) > 8 || len(tlsItem.Cert) > 65536 || len(tlsItem.Key) > 65536 {
				return limit()
			}
			for _, proto := range tlsItem.ALPN {
				if len(proto) == 0 || len(proto) > 64 {
					return limit()
				}
			}
		}
		for _, backend := range r.TunnelBackends {
			if len(backend.Addr) > 512 || len(backend.PeerKey) > 128 || len(backend.Epoch) > 256 {
				return limit()
			}
		}
		refs += len(r.Targets)
		for _, target := range r.Targets {
			if len(target) > 512 {
				return limit()
			}
		}
	}
	if p.OutboundPolicy != nil && (len(p.OutboundPolicy.Link) > MaxConfigBytes || len(p.OutboundPolicy.Type) > 64) {
		return limit()
	}
	if p.TunnelPolicy != nil {
		if len(p.TunnelPolicy.Grants)+len(p.TunnelPolicy.PendingGrants) > MaxPlanGrants {
			return limit()
		}
		for _, grants := range [][]TunnelGrant{p.TunnelPolicy.Grants, p.TunnelPolicy.PendingGrants} {
			for _, g := range grants {
				if len(g.Targets) > MaxRuleTargets || len(g.Peer) > 128 || len(g.Protocol) > 32 {
					return limit()
				}
				refs += len(g.Targets)
				for _, target := range g.Targets {
					if len(target) > 512 {
						return limit()
					}
				}
			}
		}
	}
	if refs > MaxPlanTargetRefs {
		return limit()
	}
	return nil
}

func Receipt(p RuleSyncPayload, phase, code string) *PlanReceipt {
	if p.Plan == nil {
		return nil
	}
	session, digest := p.Plan.Session, p.Plan.Digest
	if len(session) != 32 {
		session = ""
	}
	if len(digest) != 64 {
		digest = ""
	}
	return &PlanReceipt{Session: session, Digest: digest, Phase: phase, ErrorCode: code}
}

func ValidPlanErrorCode(code string) bool {
	switch code {
	case "unsupported_plan_schema", "unsupported_authorization_version", "plan_binding_mismatch", "unsupported_required_capability", "plan_size_limit", "plan_digest_mismatch", "duplicate_or_invalid_rule_id", "plan_version_conflict", "unexpected_plan_metadata":
		return true
	}
	return false
}
