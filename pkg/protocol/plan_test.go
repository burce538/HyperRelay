package protocol

import (
	"strings"
	"testing"
)

func TestPlanDigestAndMandatoryCapabilityBoundaries(t *testing.T) {
	const session = "0123456789abcdef0123456789abcdef"
	base := func() RuleSyncPayload {
		p := RuleSyncPayload{Version: 1, Rules: []RuleItem{{ID: 1, Paused: true}}}
		if err := SealPlan(&p, session, "boot"); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := ValidatePlan(base(), session, "boot"); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*RuleSyncPayload){
		func(p *RuleSyncPayload) { p.Plan.Schema++ }, func(p *RuleSyncPayload) { p.Plan.AuthorizationVersion++ },
		func(p *RuleSyncPayload) { p.Plan.Session = "different" }, func(p *RuleSyncPayload) { p.Plan.BootID = "different" },
		func(p *RuleSyncPayload) { p.Rules[0].Paused = false }, func(p *RuleSyncPayload) { p.Version++ },
		func(p *RuleSyncPayload) { p.Plan.Required[0] = "unknown-required" }, func(p *RuleSyncPayload) { p.Plan.Required = p.Plan.Required[1:] },
	} {
		p := base()
		mutate(&p)
		if ValidatePlan(p, session, "boot") == nil {
			t.Fatal("invalid plan accepted")
		}
	}
	p := base()
	p.Plan.Optional = []string{"future-observation"}
	p.Plan.Digest, _ = PlanDigest(p)
	if err := ValidatePlan(p, session, "boot"); err != nil {
		t.Fatal("unknown optional capability rejected", err)
	}
}

func TestPlanWholeEncodedSizeAndExactRuleCount(t *testing.T) {
	p := RuleSyncPayload{Version: 1, Rules: make([]RuleItem, MaxNodeRules)}
	for i := range p.Rules {
		p.Rules[i] = RuleItem{ID: uint(i + 1), Paused: true}
	}
	if err := ValidateRuleSyncShape(p); err != nil {
		t.Fatal("exact decoded count rejected", err)
	}
	p.Rules = make([]RuleItem, 64)
	for i := range p.Rules {
		p.Rules[i] = RuleItem{ID: uint(i + 1), OutboundConfig: strings.Repeat("x", MaxConfigBytes)}
	}
	if err := ValidateRuleSyncShape(p); err != nil {
		t.Fatal("individual storage fixture invalid", err)
	}
	if err := SealPlan(&p, "0123456789abcdef0123456789abcdef", "boot"); err == nil {
		t.Fatal("whole encoded size bypassed per-field bounds")
	}
}

func TestPlanStorageAndDuplicateAdmission(t *testing.T) {
	for _, p := range []RuleSyncPayload{
		{Rules: make([]RuleItem, MaxNodeRules+1)},
		{Rules: []RuleItem{{ID: 1}, {ID: 1}}},
		{Rules: []RuleItem{{ID: 1, Targets: make([]string, MaxRuleTargets+1)}}},
		{Rules: []RuleItem{{ID: 1, OutboundConfig: strings.Repeat("x", MaxConfigBytes+1)}}},
		{TunnelPolicy: &TunnelPolicy{Grants: make([]TunnelGrant, MaxPlanGrants+1)}},
	} {
		if ValidateRuleSyncShape(p) == nil {
			t.Fatal("storage/identity guard bypassed")
		}
	}
	if !ValidPlanErrorCode("plan_digest_mismatch") || ValidPlanErrorCode("credential text") {
		t.Fatal("unbounded rejection code accepted")
	}
}
