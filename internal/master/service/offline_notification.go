package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"hyperrelay/internal/master/config"
)

type offlinePolicy struct {
	GraceEnabled     bool `json:"enable_offline_node_time"`
	GraceSeconds     int  `json:"offline_node_time"`
	RetentionEnabled bool `json:"enable_offline_node_retention_time"`
	RetentionSeconds int  `json:"offline_node_retention_time"`
}

type offlineSettings struct {
	Default offlinePolicy          `json:"default"`
	Groups  map[uint]offlinePolicy `json:"groups"`
}

func validateOfflineSettings(raw string) error {
	var settings offlineSettings
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return errors.New("设备离线设置格式无效")
	}
	validate := func(policy offlinePolicy) bool {
		limit := int64((1<<63 - 1) / time.Second)
		return (!policy.GraceEnabled || (policy.GraceSeconds > 0 && int64(policy.GraceSeconds) <= limit)) &&
			(!policy.RetentionEnabled || (policy.RetentionSeconds > 0 && int64(policy.RetentionSeconds) <= limit))
	}
	if !validate(settings.Default) {
		return errors.New("全局离线宽限期和保留期必须是有效的正整数秒数")
	}
	if settings.Default.GraceEnabled && settings.Default.RetentionEnabled && settings.Default.RetentionSeconds <= settings.Default.GraceSeconds {
		return errors.New("全局离线保留期必须大于离线宽限期")
	}
	for id, policy := range settings.Groups {
		if !validate(policy) {
			return fmt.Errorf("设备组 #%d 的离线设置秒数无效", id)
		}
	}
	return nil
}

func readOfflineSettings(ctx context.Context) offlineSettings {
	var settings offlineSettings
	value, err := DefaultConfigService.GetKV(ctx, "device-offline-notify-config")
	if err != nil || json.Unmarshal([]byte(value), &settings) != nil {
		return offlineSettings{}
	}
	return settings
}

func offlineDuration(enabled bool, seconds int, fallback time.Duration) time.Duration {
	if enabled && seconds > 0 && uint64(seconds) < uint64(1<<63-1)/uint64(time.Second) {
		return time.Duration(seconds) * time.Second
	}
	return fallback
}

func (s offlineSettings) durations(group uint, fallbackGrace time.Duration) (grace, retention time.Duration) {
	grace = offlineDuration(true, config.GlobalConfig.OfflineNodeTime, fallbackGrace)
	retention = offlineDuration(true, config.GlobalConfig.OfflineRetention, 24*time.Hour)
	grace = offlineDuration(s.Default.GraceEnabled, s.Default.GraceSeconds, grace)
	retention = offlineDuration(s.Default.RetentionEnabled, s.Default.RetentionSeconds, retention)
	if override, ok := s.Groups[group]; ok {
		grace = offlineDuration(override.GraceEnabled, override.GraceSeconds, grace)
		retention = offlineDuration(override.RetentionEnabled, override.RetentionSeconds, retention)
	}
	return grace, retention
}

func (m *NodeManager) offlineEvents(now time.Time, settings offlineSettings, pendingRecovery map[string]struct{}) []telegramEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	var events []telegramEvent
	for key, node := range m.nodes {
		grace, retention := settings.durations(node.ID, node.offlineGrace)
		elapsed := now.Sub(node.LastSeen)
		_, wasOffline := pendingRecovery[key]
		label := fmt.Sprintf("设备组 %s (#%d)", node.Name, node.ID)
		if node.Hostname != "" && len(m.nodesByTokenLocked(node.Token)) > 1 {
			label = fmt.Sprintf("设备组 %s (#%d · %s)", node.Name, node.ID, node.Hostname)
		}
		if elapsed >= grace && !node.LastSeen.IsZero() {
			if !wasOffline {
				pendingRecovery[key] = struct{}{}
				events = append(events, telegramEvent{kind: "updown", group: node.ID, text: fmt.Sprintf("%s 离线", label)})
			}
			if !node.Online && elapsed-grace >= retention {
				delete(m.nodes, key)
				delete(pendingRecovery, key)
			}
		} else if node.Online && wasOffline {
			delete(pendingRecovery, key)
			events = append(events, telegramEvent{kind: "updown", group: node.ID, text: fmt.Sprintf("%s 恢复在线", label)})
		}
	}
	return events
}

func watchOfflineNodes(ctx context.Context, nodes *NodeManager) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	pendingRecovery := make(map[string]struct{})
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			settings := readOfflineSettings(ctx)
			for _, event := range nodes.offlineEvents(now, settings, pendingRecovery) {
				queueTelegramEvent(event)
			}
		}
	}
}
