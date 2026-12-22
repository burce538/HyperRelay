package service

import (
	"hyperrelay/pkg/protocol"
	"net/netip"
	"time"

	"github.com/gorilla/websocket"
)

// A persisted token reset/deletion revokes existing control sessions as well as
// future logins. Callers refresh routing after the database change commits.
func (m *NodeManager) DisconnectDeviceGroup(id uint) {
	m.mu.Lock()
	var closeList []*websocket.Conn
	for key, node := range m.nodes {
		if node.ID == id {
			node.Online = false
			delete(m.nodes, key)
			m.weights.Delete(key)
			m.weights.Delete(node.Token)
			if node.Conn != nil {
				closeList = append(closeList, node.Conn)
			}
		}
	}
	m.mu.Unlock()
	for _, conn := range closeList {
		conn.Close()
	}
}

type routeNode struct {
	InstanceID      string
	InstanceKey     string
	Weight          int
	Disabled        bool
	UDPSourceBind   bool
	SecurityVersion int
	TunnelPublicKey string
	Online          bool
	LastSeen        time.Time
	RemoteIP        string
	TunnelPort      int
	PublicAddr      string
	ProbeIP         netip.Addr
	BootID          string
	OutboundVersion int
	Outbound        protocol.OutboundStatus
}

func controlTimeout(seconds int) time.Duration {
	if seconds < 20 {
		return 30 * time.Second
	}
	return time.Duration(seconds) * time.Second
}

func (m *NodeManager) disconnectNode(node *ConnectedNode) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.isRegisteredLocked(node) || !node.Online {
		return false
	}
	node.Online = false
	return true
}

func (m *NodeManager) writeNode(node *ConnectedNode) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	defer node.Conn.Close()
	for {
		var kind int
		var payload []byte
		select {
		case <-node.done:
			return
		case msg := <-node.SendChan:
			kind, payload = websocket.TextMessage, msg
		case <-ticker.C:
			kind = websocket.PingMessage
			if node.isTunnelServer {
				m.mu.Lock()
				refresh := time.Since(node.lastSecurityPush) >= 30*time.Second
				if refresh {
					node.lastSecurityPush = time.Now()
				}
				m.mu.Unlock()
				if refresh {
					m.ScheduleRulePush(node.ID)
				}
			}
			if m.reconciliationDue(node, time.Now()) {
				m.ScheduleRulePush(node.ID)
			}
		}
		_ = node.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := node.Conn.WriteMessage(kind, payload); err != nil {
			return
		}
	}
}

func (m *NodeManager) reconciliationDue(node *ConnectedNode, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.isRegisteredLocked(node) || !node.Online || now.Sub(node.lastRulePush) < 10*time.Second {
		return false
	}
	if node.DesiredRuleVersion != 0 && node.ReportedRuleVersion == node.DesiredRuleVersion && !node.rulesDirty {
		return false
	}
	node.lastRulePush = now
	return true
}

// Called with the manager lock held. A full queue forces a clean reconnect;
// reconnect reloads the database instead of silently losing the latest state.
func enqueueRuleSync(node *ConnectedNode, payload []byte) bool {
	select {
	case node.SendChan <- payload:
		return true
	default:
		if node.Conn != nil {
			_ = node.Conn.Close()
		}
		return false
	}
}

func (m *NodeManager) deferRulePush(groupID uint) {
	m.deferRulePushWithError(groupID, "configuration_deferred")
}
func (m *NodeManager) deferRulePushWithError(groupID uint, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, node := range m.nodes {
		if node.ID == groupID && node.Online {
			node.rulesDirty = true
			node.PlanError = code
			node.lastRulePush = time.Now()
		}
	}
}
