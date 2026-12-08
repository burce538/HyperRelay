package service

import (
	"crypto/rand"
	"encoding/hex"
	"hyperrelay/pkg/protocol"
	"slices"
)

// Called only after the group's control token and tunnel identity were checked.
// Version zero is the explicitly supported RF05 control profile, not a retry
// path after failed authentication or an unsupported mandatory capability.
func (n *ConnectedNode) negotiatePlan(auth protocol.AuthPayload) bool {
	if auth.PlanVersion == 0 {
		return len(auth.PlanCapabilities) == 0
	}
	if auth.PlanVersion != protocol.PlanSchema || !protocol.SupportsPlanCapabilities(auth.PlanCapabilities) || auth.SecurityVersion < 1 || auth.PolicyVersion < 1 || auth.OutboundVersion < 1 || len(auth.BootID) != 32 {
		return false
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return false
	}
	n.PlanVersion = protocol.PlanSchema
	n.PlanSession = hex.EncodeToString(nonce[:])
	n.UDPSourceBind = slices.Contains(auth.PlanCapabilities, protocol.UDPSourceBindCapability)
	return true
}
func (n *ConnectedNode) planCapabilities() []string {
	if n.PlanVersion == protocol.PlanSchema {
		return protocol.PlanCapabilities()
	}
	return nil
}
