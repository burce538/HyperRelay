package service

import (
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
	"time"
)

type InstanceRuleSyncStatus struct {
	InstanceID         string                     `json:"instance_id,omitempty"`
	Hostname           string                     `json:"hostname,omitempty"`
	RemoteIP           string                     `json:"remote_ip,omitempty"`
	Weight             int                        `json:"weight"`
	PlanPhase          string                     `json:"plan_phase,omitempty"`
	PlanError          string                     `json:"plan_error,omitempty"`
	Pending            bool                       `json:"pending"`
	DesiredVersion     uint64                     `json:"desired_version"`
	AppliedVersion     uint64                     `json:"applied_version"`
	ReportedVersion    uint64                     `json:"reported_version"`
	TunnelPublicKey    string                     `json:"tunnel_public_key,omitempty"`
	TunnelStatus       protocol.TunnelStatus      `json:"tunnel_status"`
	OutboundGeneration uint64                     `json:"outbound_generation"`
	OutboundError      string                     `json:"outbound_error,omitempty"`
	Results            []protocol.RuleApplyResult `json:"results"`
}

type RuleSyncStatus struct {
	PlanVersion             int                        `json:"plan_version"`
	PlanPhase               string                     `json:"plan_phase,omitempty"`
	PlanError               string                     `json:"plan_error,omitempty"`
	PreparedVersion         uint64                     `json:"prepared_version"`
	Diagnostics             *diagnostics.Snapshot      `json:"diagnostics,omitempty"`
	DiagnosticsReceivedAtMS int64                      `json:"diagnostics_received_at_ms,omitempty"`
	MasterTraffic           *MasterTrafficStats        `json:"master_traffic,omitempty"`
	TunnelPublicKey         string                     `json:"tunnel_public_key,omitempty"`
	SecurityVersion         int                        `json:"security_version"`
	TunnelStatus            protocol.TunnelStatus      `json:"tunnel_status"`
	TrafficVersion          int                        `json:"traffic_version"`
	PolicyVersion           int                        `json:"policy_version"`
	OutboundVersion         int                        `json:"outbound_version"`
	OutboundGeneration      uint64                     `json:"outbound_generation"`
	OutboundError           string                     `json:"outbound_error,omitempty"`
	Pending                 bool                       `json:"pending"`
	DesiredVersion          uint64                     `json:"desired_version"`
	AppliedVersion          uint64                     `json:"applied_version"`
	ReportedVersion         uint64                     `json:"reported_version"`
	Results                 []protocol.RuleApplyResult `json:"results"`
	Instances               []InstanceRuleSyncStatus   `json:"instances,omitempty"`
}

func (m *NodeManager) acceptRuleAck(node *ConnectedNode, ack protocol.RuleSyncAckPayload) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.isRegisteredLocked(node) || ack.Version == 0 || ack.Version != node.DesiredRuleVersion {
		return false
	}
	if node.PlanVersion == protocol.PlanSchema {
		if ack.Plan == nil || ack.Plan.Session != node.PlanSession || ack.Plan.Digest != node.expectedPlanDigest {
			return false
		}
		switch ack.Plan.Phase {
		case "prepared":
			if len(ack.Results) != 0 || ack.Plan.ErrorCode != "" {
				return false
			}
			node.PreparedRuleVersion = ack.Version
			if node.ReportedRuleVersion != ack.Version {
				node.PlanPhase = "prepared"
			}
			return true
		case "rejected":
			if len(ack.Results) != 0 || !protocol.ValidPlanErrorCode(ack.Plan.ErrorCode) {
				return false
			}
			node.ReportedRuleVersion = ack.Version
			node.PlanPhase = "rejected"
			node.PlanError = ack.Plan.ErrorCode
			node.RuleResults = nil
			return true
		case "applied", "failed":
			if ack.Plan.ErrorCode != "" && ack.Plan.ErrorCode != "application_failed" {
				return false
			}
		default:
			return false
		}
	} else if ack.Plan != nil {
		return false
	}
	if len(ack.Results) != len(node.expectedRuleIDs) {
		return false
	}

	seen := make(map[uint]bool, len(ack.Results))
	complete := ack.Plan == nil || ack.Plan.Phase == "applied"
	for _, result := range ack.Results {
		if !node.expectedRuleIDs[result.RuleID] || seen[result.RuleID] {
			return false
		}
		seen[result.RuleID] = true
		if result.State != "running" && result.State != "paused" && result.State != "failed" {
			return false
		}
		if result.State == "failed" {
			complete = false
		}
	}
	if ack.OutboundStatus != nil {
		node.Outbound = *ack.OutboundStatus
	}
	if ack.TunnelStatus != nil {
		node.TunnelStatus = *ack.TunnelStatus
	}
	if node.SecurityVersion >= 1 && node.isTunnelServer && (ack.TunnelStatus == nil || !ack.TunnelStatus.Ready || ack.TunnelStatus.Error != "") {
		complete = false
	}
	if node.OutboundVersion >= 1 && node.expectedOutboundFingerprint != "" {
		if ack.OutboundStatus == nil || ack.OutboundStatus.Fingerprint != node.expectedOutboundFingerprint || ack.OutboundStatus.Error != "" {
			complete = false
		}
	}
	node.RuleResults = append([]protocol.RuleApplyResult(nil), ack.Results...)
	node.ReportedRuleVersion = ack.Version
	node.PlanPhase = "failed"
	node.PlanError = "application_failed"
	if complete {
		node.PlanPhase = "applied"
		node.PlanError = ""
	}
	if complete {
		node.AppliedRuleVersion = ack.Version
		node.lastRuleSync = time.Now()
	}
	return true
}

func (m *NodeManager) GetRuleSyncStatus(groupID uint) (RuleSyncStatus, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var onlineNodes []*ConnectedNode
	for _, node := range m.nodes {
		if node.ID == groupID && node.Online {
			onlineNodes = append(onlineNodes, node)
		}
	}
	if len(onlineNodes) == 0 {
		return RuleSyncStatus{}, false
	}
	sortConnectedNodes(onlineNodes)
	primary := onlineNodes[0]
	status := RuleSyncStatus{
		PlanVersion:             primary.PlanVersion,
		PlanPhase:               primary.PlanPhase,
		PlanError:               primary.PlanError,
		PreparedVersion:         primary.PreparedRuleVersion,
		Diagnostics:             primary.Diagnostics,
		DiagnosticsReceivedAtMS: primary.DiagnosticsReceivedAtMS,
		TunnelPublicKey:         primary.TunnelPublicKey,
		SecurityVersion:         primary.SecurityVersion,
		TunnelStatus:            primary.TunnelStatus,
		TrafficVersion:          primary.TrafficVersion,
		PolicyVersion:           primary.PolicyVersion,
		OutboundVersion:         primary.OutboundVersion,
		OutboundGeneration:      primary.Outbound.Generation,
		OutboundError:           primary.Outbound.Error,
		Pending:                 primary.rulesDirty || primary.ReportedRuleVersion != primary.DesiredRuleVersion,
		DesiredVersion:          primary.DesiredRuleVersion,
		AppliedVersion:          primary.AppliedRuleVersion,
		ReportedVersion:         primary.ReportedRuleVersion,
		Results:                 append([]protocol.RuleApplyResult(nil), primary.RuleResults...),
	}
	if len(onlineNodes) > 1 {
		status.Instances = make([]InstanceRuleSyncStatus, 0, len(onlineNodes))
		for _, node := range onlineNodes {
			instPending := node.rulesDirty || node.ReportedRuleVersion != node.DesiredRuleVersion
			if instPending {
				status.Pending = true
			}
			if (node.PlanPhase == "rejected" || node.PlanPhase == "failed") && status.PlanPhase != "rejected" {
				status.PlanPhase = node.PlanPhase
				if status.PlanError == "" {
					status.PlanError = node.PlanError
				}
			}
			status.Instances = append(status.Instances, InstanceRuleSyncStatus{
				InstanceID:         node.InstanceID,
				Hostname:           node.Hostname,
				RemoteIP:           node.RemoteIP,
				Weight:             m.GetNodeWeightForNode(node),
				PlanPhase:          node.PlanPhase,
				PlanError:          node.PlanError,
				Pending:            instPending,
				DesiredVersion:     node.DesiredRuleVersion,
				AppliedVersion:     node.AppliedRuleVersion,
				ReportedVersion:    node.ReportedRuleVersion,
				TunnelPublicKey:    node.TunnelPublicKey,
				TunnelStatus:       node.TunnelStatus,
				OutboundGeneration: node.Outbound.Generation,
				OutboundError:      node.Outbound.Error,
				Results:            append([]protocol.RuleApplyResult(nil), node.RuleResults...),
			})
		}
	}
	return status, true
}

// FailedForwardRuleIDs reports rule failures from each connected node's
// current plan acknowledgement.
func (m *NodeManager) FailedForwardRuleIDs() map[uint]struct{} {
	m.mu.RLock()
	defer m.mu.RUnlock()
	failed := make(map[uint]struct{})
	for _, node := range m.nodes {
		if !node.Online || node.PlanPhase != "failed" || node.ReportedRuleVersion != node.DesiredRuleVersion {
			continue
		}
		for _, result := range node.RuleResults {
			if result.State == "failed" {
				failed[result.RuleID] = struct{}{}
			}
		}
	}
	return failed
}

func (m *NodeManager) outboundStatus(node *ConnectedNode) protocol.OutboundStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return node.Outbound
}
