package agent

import (
	"errors"
	"hyperrelay/pkg/protocol"
)

// One value per authenticated websocket. A Master restart or reconnect creates
// a fresh session; a stale websocket cannot transfer its sequence or identity.
type planControlSession struct {
	version       int
	session, boot string
	highest       uint64
	digest        string
}

func newPlanControlSession(auth protocol.AuthRespPayload, boot string) (*planControlSession, error) {
	s := &planControlSession{version: auth.PlanVersion, session: auth.PlanSession, boot: boot}
	if auth.PlanVersion == 0 {
		if auth.PlanSession != "" || len(auth.PlanCapabilities) != 0 {
			return nil, errors.New("invalid legacy plan negotiation")
		}
		return s, nil
	}
	if auth.PlanVersion != protocol.PlanSchema || len(auth.PlanSession) != 32 || !protocol.SupportsPlanCapabilities(auth.PlanCapabilities) {
		return nil, errors.New("unsupported plan negotiation")
	}
	return s, nil
}
func (s *planControlSession) admit(p protocol.RuleSyncPayload) (bool, error) {
	if p.Version < s.highest || (p.Version == 0 && s.highest > 0) {
		return false, nil
	}
	if s.version == protocol.PlanSchema {
		if p.Version == 0 {
			return false, errors.New("plan_version_conflict")
		}
		if err := protocol.ValidatePlan(p, s.session, s.boot); err != nil {
			return false, err
		}
		if p.Version == s.highest && s.digest != "" && p.Plan.Digest != s.digest {
			return false, errors.New("plan_version_conflict")
		}
	} else {
		if p.Plan != nil {
			return false, errors.New("unexpected_plan_metadata")
		}
		if err := protocol.ValidateRuleSyncStorage(p); err != nil {
			return false, err
		}
	}
	s.highest = p.Version
	if p.Plan != nil {
		s.digest = p.Plan.Digest
	}
	return true, nil
}
