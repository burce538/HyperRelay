package service

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/forwarder"
)

type allowTargetGroupMeta struct {
	ID            uint
	UID           int64
	Type          string
	ConnectHost   string
	Token         string
	FallbackGroup int64
}

func (m allowTargetGroupMeta) deviceGroup() model.DeviceGroup {
	return model.DeviceGroup{
		ID:            m.ID,
		UID:           m.UID,
		Type:          m.Type,
		ConnectHost:   m.ConnectHost,
		Token:         m.Token,
		FallbackGroup: m.FallbackGroup,
	}
}

type allowTargetRuleMeta struct {
	UID            int64
	DeviceGroupIn  int64
	DeviceGroupOut int64
	Config         string
}

type allowTargetChainMeta struct {
	GroupID uint
	ThisHop int
	NextHop int
}

// computeDeviceGroupAllowTargets derives deduplicated, port-scoped CIDR@port entries
// for each device group from the forwarding rules whose outbound dials terminate on it.
func computeDeviceGroupAllowTargets(ctx context.Context, targetGroups []model.DeviceGroup) map[uint]string {
	if len(targetGroups) == 0 || model.DB == nil {
		return nil
	}

	var allGroups []allowTargetGroupMeta
	if err := model.DB.WithContext(ctx).Model(&model.DeviceGroup{}).
		Select("id, uid, type, connect_host, token, fallback_group").
		Find(&allGroups).Error; err != nil {
		return nil
	}
	var rules []allowTargetRuleMeta
	if err := model.DB.WithContext(ctx).Model(&model.ForwardRule{}).
		Select("uid, device_group_in, device_group_out, config").
		Find(&rules).Error; err != nil {
		return nil
	}
	if len(rules) == 0 {
		return nil
	}
	var hops []allowTargetChainMeta
	if err := model.DB.WithContext(ctx).Model(&model.ChainOutbound{}).
		Select("group_id, this_hop, next_hop").
		Find(&hops).Error; err != nil {
		return nil
	}
	var adminIDs []uint
	if err := model.DB.WithContext(ctx).Model(&model.User{}).
		Where("admin = ?", true).
		Pluck("id", &adminIDs).Error; err != nil {
		return nil
	}

	needed := make(map[uint]struct{}, len(targetGroups))
	for _, g := range targetGroups {
		needed[g.ID] = struct{}{}
	}
	groupByID := make(map[uint]allowTargetGroupMeta, len(allGroups))
	for _, g := range allGroups {
		groupByID[g.ID] = g
	}
	adminUIDs := make(map[int64]bool, len(adminIDs))
	for _, id := range adminIDs {
		adminUIDs[int64(id)] = true
	}
	chainTerminal := make(map[uint]uint)
	for _, hop := range hops {
		if hop.NextHop == 0 && hop.ThisHop > 0 {
			chainTerminal[hop.GroupID] = uint(hop.ThisHop)
		}
	}

	resolveTerminals := func(dgID uint) []uint {
		dg, ok := groupByID[dgID]
		if !ok {
			return nil
		}
		modelDG := dg.deviceGroup()
		var out []uint
		if modelDG.IsChain() {
			if term := chainTerminal[dg.ID]; term > 0 {
				out = append(out, term)
			}
		} else if !modelDG.IsAgentOnly() {
			out = append(out, dg.ID)
		}
		if dg.FallbackGroup > 0 {
			if fb, ok := groupByID[uint(dg.FallbackGroup)]; ok {
				fbModel := fb.deviceGroup()
				if fbModel.IsChain() {
					if term := chainTerminal[fb.ID]; term > 0 {
						out = append(out, term)
					}
				} else if !fbModel.IsAgentOnly() {
					out = append(out, fb.ID)
				}
			}
		}
		return out
	}

	targetSets := make(map[uint]map[string]struct{})
	for _, r := range rules {
		var dialers []uint
		if r.DeviceGroupOut == 0 {
			if r.DeviceGroupIn > 0 {
				dialers = []uint{uint(r.DeviceGroupIn)}
			}
		} else {
			dialers = resolveTerminals(uint(r.DeviceGroupOut))
		}
		if len(dialers) == 0 {
			continue
		}

		// Skip DB work for rules targeting groups outside the requested subset.
		matchedAny := false
		for _, id := range dialers {
			if _, ok := needed[id]; ok {
				matchedAny = true
				break
			}
		}
		if !matchedAny {
			continue
		}

		ruleCfg := model.ParseForwardRuleConfig(r.Config)
		if len(ruleCfg.Targets) == 0 {
			continue
		}

		for _, id := range dialers {
			if _, ok := needed[id]; !ok {
				continue
			}
			dg, ok := groupByID[id]
			if !ok {
				continue
			}
			modelDG := dg.deviceGroup()
			if modelDG.IsAgentOnly() || modelDG.IsChain() {
				continue
			}
			allowPrivate := adminUIDs[r.UID] || (modelDG.IsSingleTunnel() && r.UID > 0 && r.UID == dg.UID)

			set := targetSets[id]
			for _, rawTarget := range ruleCfg.Targets {
				entries := formatAllowTargetEntries(rawTarget, dg, allowPrivate)
				for _, entry := range entries {
					if set == nil {
						set = make(map[string]struct{})
						targetSets[id] = set
					}
					set[entry] = struct{}{}
				}
			}
		}
	}

	if len(targetSets) == 0 {
		return nil
	}
	result := make(map[uint]string, len(targetSets))
	for id, set := range targetSets {
		entries := make([]string, 0, len(set))
		for entry := range set {
			entries = append(entries, entry)
		}
		sort.Strings(entries)
		result[id] = strings.Join(entries, ",")
	}
	return result
}

func formatAllowTargetEntries(rawTarget string, dg allowTargetGroupMeta, allowPrivate bool) []string {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(rawTarget))
	if err != nil {
		return nil
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil
	}

	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = append(ips, ip)
	} else {
		// If target uses a hostname matching connect_host and nodes are online,
		// use all online instances' observed probeIP/RemoteIP without blocking DNS lookups.
		connectHost := stripOptionalPort(dg.ConnectHost)
		if connectHost == "" || !strings.EqualFold(host, connectHost) || GlobalNodeManager == nil {
			return nil
		}
		for _, node := range GlobalNodeManager.GetNodesByToken(dg.Token) {
			if !node.Online {
				continue
			}
			ip := node.probeIP
			if !ip.IsValid() {
				ip = parseProbeIP(node.RemoteIP)
			}
			if ip.IsValid() {
				ips = append(ips, ip)
			}
		}
	}

	var out []string
	for _, ip := range ips {
		ip = ip.Unmap()
		if forwarder.AlwaysDeniedDestination(ip) {
			continue
		}
		if ip.IsPrivate() && !allowPrivate {
			continue
		}
		bits := 32
		if ip.Is6() {
			bits = 128
		}
		out = append(out, fmt.Sprintf("%s/%d@%d", ip.String(), bits, port))
	}
	return out
}

func stripOptionalPort(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return host
	}
	return strings.Trim(trimmed, "[]")
}
