package service

import "github.com/gorilla/websocket"

// One background worker and one pending group ID per group. No version payloads
// or database snapshots are retained here. The direct synchronous entry remains
// available for explicit request/reply callers and deterministic compilation.
func (m *NodeManager) ScheduleRulePush(id uint) {
	if id == 0 {
		return
	}
	m.scheduleMu.Lock()
	if m.scheduled == nil {
		m.scheduled = make(map[uint]bool)
	}
	if m.scheduled[id] {
		m.scheduleMu.Unlock()
		return
	}
	if len(m.scheduleQueue) >= maxPlanGroups {
		m.scheduleMu.Unlock()
		m.deferRulePushWithError(id, "plan_schedule_full")
		return
	}
	m.scheduled[id] = true
	m.scheduleQueue = append(m.scheduleQueue, id)
	if !m.scheduleRunning {
		m.scheduleRunning = true
		go m.runScheduledPlans()
	}
	m.scheduleMu.Unlock()
}
func (m *NodeManager) runScheduledPlans() {
	for {
		m.scheduleMu.Lock()
		if len(m.scheduleQueue) == 0 {
			m.scheduleQueue = nil
			m.scheduled = nil
			m.scheduleRunning = false
			m.scheduleMu.Unlock()
			return
		}
		id := m.scheduleQueue[0]
		m.scheduleQueue = m.scheduleQueue[1:]
		delete(m.scheduled, id)
		m.scheduleMu.Unlock()
		m.PushRulesForDeviceGroup(id)
	}
}
func (m *NodeManager) ScheduleAllRulePlans() {
	m.mu.RLock()
	ids := make([]uint, 0, len(m.nodes))
	for _, n := range m.nodes {
		if n.Online {
			ids = append(ids, n.ID)
		}
	}
	m.mu.RUnlock()
	for _, id := range ids {
		m.ScheduleRulePush(id)
	}
}
func (m *NodeManager) prunePlanNodes(input *planSnapshot) {
	var closeList []*websocket.Conn
	m.mu.Lock()
	for key, n := range m.nodes {
		g, exists := input.groups[n.ID]
		if exists && g.Token == n.Token {
			continue
		}
		n.Online = false
		delete(m.nodes, key)
		m.weights.Delete(key)
		m.weights.Delete(n.Token)
		if n.Conn != nil {
			closeList = append(closeList, n.Conn)
		}
	}
	m.mu.Unlock()
	for _, c := range closeList {
		_ = c.Close()
	}
}
