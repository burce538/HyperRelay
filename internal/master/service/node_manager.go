package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

type ConnectedNode struct {
	PlanVersion                 int    `json:"-"`
	PlanSession                 string `json:"-"`
	expectedPlanDigest          string
	PreparedRuleVersion         uint64                `json:"-"`
	PlanPhase                   string                `json:"-"`
	PlanError                   string                `json:"-"`
	Diagnostics                 *diagnostics.Snapshot `json:"-"`
	DiagnosticsReceivedAtMS     int64                 `json:"-"`
	SecurityVersion             int                   `json:"-"`
	TunnelPublicKey             string                `json:"-"`
	TunnelStatus                protocol.TunnelStatus `json:"-"`
	lastSecurityPush            time.Time
	isTunnelServer              bool
	TrafficVersion              int    `json:"-"`
	TrafficStream               string `json:"-"`
	ID                          uint   `json:"id"`
	InstanceID                  string `json:"instance_id,omitempty"`
	Name                        string `json:"name"`
	Hostname                    string `json:"-"`
	UDPSourceBind               bool   `json:"-"`
	Token                       string `json:"token"`
	Type                        string `json:"type"`
	RemoteIP                    string `json:"remote_ip"`
	TunnelPort                  int    `json:"tunnel_port,omitempty"`
	PublicAddr                  string `json:"public_addr,omitempty"`
	probeIP                     netip.Addr
	Version                     string    `json:"version"`
	Online                      bool      `json:"online"`
	ConnectedAt                 time.Time `json:"connected_at"`
	LastSeen                    time.Time `json:"last_seen"`
	offlineGrace                time.Duration
	Metrics                     protocol.SystemMetrics     `json:"metrics"`
	Conn                        *websocket.Conn            `json:"-"`
	SendChan                    chan []byte                `json:"-"`
	DesiredRuleVersion          uint64                     `json:"desired_rule_version"`
	AppliedRuleVersion          uint64                     `json:"applied_rule_version"`
	ReportedRuleVersion         uint64                     `json:"reported_rule_version"`
	RuleResults                 []protocol.RuleApplyResult `json:"-"`
	expectedRuleIDs             map[uint]bool
	lastRulePush                time.Time
	lastRuleSync                time.Time
	BootID                      string                   `json:"-"`
	Maintenance                 protocol.NodeMaintenance `json:"-"`
	PolicyVersion               int                      `json:"-"`
	OutboundVersion             int                      `json:"-"`
	Outbound                    protocol.OutboundStatus  `json:"-"`
	expectedOutboundFingerprint string
	rulesDirty                  bool
	done                        chan struct{}
}

type NodeManager struct {
	scheduleMu      sync.Mutex
	scheduled       map[uint]bool
	scheduleQueue   []uint
	scheduleRunning bool
	mu              sync.RWMutex
	pushMu          sync.Mutex
	startedAt       time.Time
	nodes           map[string]*ConnectedNode // Key: InstanceKey (Token#InstanceID, or bare Token in legacy tests)
	pendingLG       sync.Map                  // map[string]pendingProbe
	weights         sync.Map                  // map[string]int (keyed by InstanceKey, with bare Token fallback)
	probeMu         sync.Mutex
	probeUsers      map[uint]int
	probeCount      int
	ruleVersion     uint64
	maintenanceMu   sync.Mutex
	terminals       map[string]*terminalTicket
	updates         map[string]*nodeUpdateJob
}

var GlobalNodeManager = &NodeManager{
	nodes:     make(map[string]*ConnectedNode),
	startedAt: time.Now(),
}

var controlUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return len(r.Header.Values("Origin")) == 0 },
}

var probeUpgrader = websocket.Upgrader{Subprotocols: []string{middleware.StatusWebSocketProtocol}, CheckOrigin: middleware.SameOrigin}

type pendingProbe struct {
	node     *ConnectedNode
	response chan protocol.LookingGlassRespPayload
}

// InstanceKey 返回该物理节点实例在 NodeManager 中的唯一注册键。
// 当 InstanceID 为空时退化为 bare Token，保持与既有单实例测试及调用方兼容。
func (n *ConnectedNode) InstanceKey() string {
	if n == nil {
		return ""
	}
	if n.InstanceID != "" {
		return n.Token + "#" + n.InstanceID
	}
	return n.Token
}

func (n *ConnectedNode) Handle(multi bool) string {
	if n == nil {
		return ""
	}
	if multi && n.InstanceID != "" {
		return fmt.Sprintf("node-%d-%s", n.ID, n.InstanceID)
	}
	return fmt.Sprintf("node-%d", n.ID)
}

func deriveInstanceID(auth protocol.AuthPayload) string {
	if s := strings.TrimSpace(auth.TrafficStream); len(s) >= 12 {
		return s[:12]
	}
	if b := strings.TrimSpace(auth.BootID); len(b) >= 12 {
		return b[:12]
	}
	tok := middleware.GenerateToken()
	if len(tok) >= 12 {
		return tok[:12]
	}
	return tok
}

func (m *NodeManager) isRegisteredLocked(node *ConnectedNode) bool {
	if node == nil {
		return false
	}
	if m.nodes[node.InstanceKey()] == node {
		return true
	}
	return node.InstanceID == "" && m.nodes[node.Token] == node
}

func (m *NodeManager) nodeKeyLocked(node *ConnectedNode) string {
	if node == nil {
		return ""
	}
	key := node.InstanceKey()
	if m.nodes[key] == node {
		return key
	}
	if m.nodes[node.Token] == node {
		return node.Token
	}
	return key
}

func sortConnectedNodes(list []*ConnectedNode) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].InstanceID != list[j].InstanceID {
			return list[i].InstanceID < list[j].InstanceID
		}
		if !list[i].ConnectedAt.Equal(list[j].ConnectedAt) {
			return list[i].ConnectedAt.Before(list[j].ConnectedAt)
		}
		return list[i].BootID < list[j].BootID
	})
}

func (m *NodeManager) nodesByTokenLocked(token string) []*ConnectedNode {
	var list []*ConnectedNode
	for key, n := range m.nodes {
		if n != nil && (n.Token == token || (n.Token == "" && key == token)) {
			list = append(list, n)
		}
	}
	sortConnectedNodes(list)
	return list
}

func (m *NodeManager) findNodeByKeyLocked(key string) *ConnectedNode {
	if key == "" {
		return nil
	}
	if n := m.nodes[key]; n != nil {
		return n
	}
	if idx := strings.IndexByte(key, '#'); idx > 0 {
		tok, inst := key[:idx], key[idx+1:]
		for _, n := range m.nodes {
			if n != nil && n.Token == tok && n.InstanceID == inst {
				return n
			}
		}
		return nil
	}
	var fallback *ConnectedNode
	for _, n := range m.nodesByTokenLocked(key) {
		if n.Online {
			return n
		}
		if fallback == nil {
			fallback = n
		}
	}
	return fallback
}

// GetNodeWeightForNode 返回指定节点实例的权重（优先实例级，缺省回退设备组级，默认 1）
func (m *NodeManager) GetNodeWeightForNode(node *ConnectedNode) int {
	if node == nil {
		return 1
	}
	if key := node.InstanceKey(); key != "" {
		if val, ok := m.weights.Load(key); ok {
			if w, ok := val.(int); ok {
				return w
			}
		}
	}
	return m.GetNodeWeight(node.Token)
}

// isHTTPSControlRequest 判断节点控制信道是否经由 HTTPS 接入：
// 1. 主控直连 TLS (r.TLS != nil)；
// 2. 来自 config.GlobalConfig.TrustedProxies 可信反代（如 Caddy / Nginx）且携带 X-Forwarded-Proto: https。
// 未在 trusted-proxies 内的来源即使伪造 X-Forwarded-Proto 也会被严格拒绝。
func isHTTPSControlRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if len(config.GlobalConfig.TrustedProxies) == 0 {
		return false
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if idx := strings.IndexByte(proto, ','); idx >= 0 {
		proto = strings.TrimSpace(proto[:idx])
	}
	if !strings.EqualFold(proto, "https") {
		return false
	}
	remoteAddr := parseProbeIP(r.RemoteAddr)
	if !remoteAddr.IsValid() {
		return false
	}
	for _, entry := range config.GlobalConfig.TrustedProxies {
		entry = strings.TrimSpace(entry)
		if ip, err := netip.ParseAddr(entry); err == nil {
			if remoteAddr == ip.Unmap() {
				return true
			}
			continue
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Bits() > 0 {
			if prefix.Contains(remoteAddr) {
				return true
			}
		}
	}
	return false
}

// HandleWebSocketConnection 处理节点端长连接握手与控制信道
func (m *NodeManager) HandleWebSocketConnection(w http.ResponseWriter, r *http.Request, clientIP string) {
	conn, err := controlUpgrader.Upgrade(w, r, nil)
	if err != nil {
		logrus.Errorf("WebSocket 升级失败: %v", err)
		return
	}
	defer conn.Close()
	conn.SetReadLimit(2 << 20)

	remoteIP := r.RemoteAddr
	token := r.URL.Query().Get("token")

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	// 1. 等待第一帧 Auth 鉴权
	_, msgBytes, err := conn.ReadMessage()
	if err != nil {
		return
	}

	var authMsg protocol.Message
	if err := json.Unmarshal(msgBytes, &authMsg); err != nil || authMsg.Type != protocol.MsgTypeAuth {
		return
	}

	authPayloadBytes, _ := json.Marshal(authMsg.Payload)
	var authPayload protocol.AuthPayload
	_ = json.Unmarshal(authPayloadBytes, &authPayload)

	if len(authPayload.Token) > 256 || len(authPayload.BootID) > 64 || len(authPayload.Hostname) > 256 || len(authPayload.Version) > 128 || len(authPayload.TunnelPublicKey) > 128 || len(authPayload.TrafficStream) > 64 || len(authPayload.PlanCapabilities) > 8 {
		return
	}
	if authPayload.TargetPolicyVersion != 1 {
		_ = conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuthResp, Payload: protocol.AuthRespPayload{
			Message: "节点需要升级至支持目标地址安全策略的版本",
		}})
		return
	}
	if authPayload.Token != "" {
		token = authPayload.Token
	}

	// 2. 数据库中校验 Token 合法性
	var dg model.DeviceGroup
	if err := model.DB.Where("token = ?", token).First(&dg).Error; err != nil {
		logrus.Warn("未授权节点尝试连接")
		resp, _ := json.Marshal(protocol.Message{
			Type: protocol.MsgTypeAuthResp,
			Payload: protocol.AuthRespPayload{
				Success: false,
				Message: "Token 无效或设备组不存在",
			},
		})
		_ = conn.WriteMessage(websocket.TextMessage, resp)
		return
	}

	// 3. 注册到在线节点池（支持 1:N 多物理节点挂载）
	instanceID := deriveInstanceID(authPayload)
	tunnelPort := authPayload.TunnelPort
	if tunnelPort < 0 || tunnelPort > 65535 {
		tunnelPort = 0
	}
	publicAddr := sanitizeNodePublicAddr(authPayload.PublicAddr)
	nowConnected := time.Now()
	node := &ConnectedNode{
		ID:              dg.ID,
		InstanceID:      instanceID,
		TrafficVersion:  authPayload.TrafficVersion,
		TrafficStream:   authPayload.TrafficStream,
		Name:            dg.Name,
		Hostname:        strings.TrimSpace(authPayload.Hostname),
		Token:           token,
		Type:            dg.Type,
		RemoteIP:        remoteIP,
		TunnelPort:      tunnelPort,
		PublicAddr:      publicAddr,
		probeIP:         parseProbeIP(clientIP),
		Version:         authPayload.Version,
		BootID:          authPayload.BootID,
		PolicyVersion:   authPayload.PolicyVersion,
		OutboundVersion: authPayload.OutboundVersion,
		Online:          true,
		ConnectedAt:     nowConnected,
		LastSeen:        nowConnected,
		offlineGrace:    controlTimeout(dg.DownSec),
		Conn:            conn,
		SendChan:        make(chan []byte, 64),
		done:            make(chan struct{}),
	}
	if isHTTPSControlRequest(r) && authPayload.Maintenance != nil {
		cap := *authPayload.Maintenance
		if len(cap.Build) <= 64 && len(cap.Arch) <= 16 {
			node.Maintenance = cap
		}
	}
	if !node.captureTunnelIdentity(authPayload, dg) || !node.negotiatePlan(authPayload) {
		return
	}

	trafficOwner, trafficThrough := "", uint64(0)
	trafficVersion := 1
	if authPayload.TrafficVersion >= 1 {
		var e error
		trafficOwner, trafficThrough, e = bindTrafficProducer(dg.ID, authPayload.TrafficStream)
		if e != nil {
			logrus.Warn("节点计量身份未能确认，保留原账本并拒绝新控制会话")
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuthResp, Payload: protocol.AuthRespPayload{Success: false, Message: "计量身份确认失败，请保留原账本并检查存储或迁移状态"}})
			return
		}
		if authPayload.TrafficVersion >= 2 {
			trafficVersion = 2
		}
	}
	if authPayload.OutboundStatus != nil {
		node.Outbound = *authPayload.OutboundStatus
	}
	nodeKey := node.InstanceKey()
	m.mu.Lock()
	previous := m.nodes[nodeKey]
	if previous == nil {
		if len(m.nodes) >= maxPlanGroups*4 {
			m.mu.Unlock()
			return
		}
		if int64(len(m.nodesByTokenLocked(token))) >= trafficAdmissionLimits.groupStreams {
			m.mu.Unlock()
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuthResp, Payload: protocol.AuthRespPayload{Success: false, Message: "该设备组在线物理节点数已达上限 (32)"}})
			return
		}
	}
	m.nodes[nodeKey] = node
	m.mu.Unlock()
	if previous != nil && previous.Conn != nil {
		_ = previous.Conn.Close()
	}

	logrus.Infof("节点上线成功: [%s] (ID: %d, Instance: %s, Type: %s, IP: %s)", dg.Name, dg.ID, node.InstanceID, dg.Type, remoteIP)

	defer func() {
		close(node.done)
		if m.disconnectNode(node) {
			logrus.Warnf("节点下线: [%s] (ID: %d, Instance: %s)", dg.Name, dg.ID, node.InstanceID)
			m.CheckAndPushFailoverRules(dg.ID)
		}
	}()
	tunnelPolicy, policyErr := m.serverTunnelPolicyForNode(dg, nodeKey, m.routeSnapshot())
	if policyErr != nil {
		return
	}
	// 回复鉴权成功
	authResp, _ := json.Marshal(protocol.Message{
		Type: protocol.MsgTypeAuthResp,
		Payload: protocol.AuthRespPayload{
			Success: true, TunnelPolicy: tunnelPolicy,
			PlanVersion: node.PlanVersion, PlanSession: node.PlanSession, PlanCapabilities: node.planCapabilities(),
			TrafficVersion: trafficVersion, TrafficOwner: trafficOwner, TrafficAppliedThrough: trafficThrough,
			Message:               "上线成功",
			NodeID:                dg.ID,
			Name:                  dg.Name,
			ControlTimeoutSeconds: int(controlTimeout(dg.DownSec) / time.Second),
			OutboundPolicy:        serverOutboundPolicy(dg),
		},
	})
	if len(authResp) > protocol.MaxControlBytes {
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, authResp); err != nil {
		return
	}

	// One writer owns data and ping frames; any write failure wakes ReadMessage.
	timeout := controlTimeout(dg.DownSec)
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	conn.SetPongHandler(func(string) error {
		m.mu.Lock()
		if m.isRegisteredLocked(node) {
			node.LastSeen = time.Now()
		}
		m.mu.Unlock()
		return conn.SetReadDeadline(time.Now().Add(timeout))
	})
	go m.writeNode(node)

	// 立即下发当前设备组的规则
	m.ScheduleAllRulePlans()

	// 4. 监听客户端心跳与状态
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}

		var msg protocol.Message
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}

		switch msg.Type {
		case protocol.MsgTypeHeartbeat:
			hbBytes, _ := json.Marshal(msg.Payload)
			var hb protocol.HeartbeatPayload
			if err := json.Unmarshal(hbBytes, &hb); err == nil {
				valid := validDiagnostics(hb.Diagnostics, node.BootID)
				m.mu.Lock()
				if m.isRegisteredLocked(node) {
					node.Metrics = hb.Metrics
					if valid {
						node.Diagnostics = hb.Diagnostics
						node.DiagnosticsReceivedAtMS = time.Now().UnixMilli()
					}
					node.LastSeen = time.Now()
				}
				m.mu.Unlock()
				m.observeUpdateRestart(node)
				_ = conn.SetReadDeadline(time.Now().Add(timeout))
			}
		case protocol.MsgTypeRuleReport:
			repBytes, _ := json.Marshal(msg.Payload)
			var report protocol.RuleReportPayload
			if json.Unmarshal(repBytes, &report) != nil {
				continue
			}
			if node.TrafficVersion >= 1 {
				ack, e := AcceptTrafficBatch(dg.ID, node.TrafficStream, report)
				if e != nil {
					logrus.WithField("category", model.DatabaseErrorKind(e)).Warn("流量批次未能持久接收，节点将重试")
					continue
				}
				bytes, _ := json.Marshal(protocol.Message{Type: protocol.MsgTypeTrafficAck, Payload: ack})
				if !enqueueRuleSync(node, bytes) {
					return
				}
			} else {
				// Compatibility reports remain best-effort; only owned rules may be charged.
				if len(report.Stats) > 4096 {
					continue
				}
				ids := make([]uint, 0, len(report.Stats))
				for _, item := range report.Stats {
					ids = append(ids, item.RuleID)
				}
				var owned []model.ForwardRule
				if len(ids) > 0 && model.DB.Where("id IN ? AND device_group_in = ?", ids, dg.ID).Find(&owned).Error == nil {
					valid := make(map[uint]bool)
					for _, r := range owned {
						valid[r.ID] = true
					}
					for _, item := range report.Stats {
						if !valid[item.RuleID] || item.Bytes == 0 || item.Bytes > math.MaxInt64 {
							continue
						}
						GlobalTrafficAggregator.RecordTraffic(item.RuleID, dg.ID, item.Bytes)
					}
				}
			}
		case protocol.MsgTypeRuleSyncAck:
			ackBytes, _ := json.Marshal(msg.Payload)
			var ack protocol.RuleSyncAckPayload
			if json.Unmarshal(ackBytes, &ack) == nil {
				before := m.outboundStatus(node)
				if m.acceptRuleAck(node, ack) && before != m.outboundStatus(node) {
					m.CheckAndPushFailoverRules(dg.ID)
				}
			}
		case protocol.MsgTypeLookingGlassResp:
			respBytes, _ := json.Marshal(msg.Payload)
			var respPayload protocol.LookingGlassRespPayload
			if err := json.Unmarshal(respBytes, &respPayload); err == nil && respPayload.ReqID != "" {
				if chVal, ok := m.pendingLG.Load(respPayload.ReqID); ok {
					if pending := chVal.(pendingProbe); pending.node == node {
						select {
						case pending.response <- respPayload:
						default:
						}
					}
				}
			}
		case protocol.MsgTypeTerminal:
			raw, _ := json.Marshal(msg.Payload)
			var frame protocol.TerminalFrame
			if json.Unmarshal(raw, &frame) == nil {
				m.acceptTerminalFrame(node, frame)
			}
		case protocol.MsgTypeUpdateReport:
			raw, _ := json.Marshal(msg.Payload)
			var report protocol.NodeUpdateReport
			if json.Unmarshal(raw, &report) == nil {
				m.acceptUpdateReport(node, report)
			}
		}
	}

}

// CheckAndPushFailoverRules 当节点上线或下线时，检查是否有规则需要故障转移或恢复并推送
func (m *NodeManager) CheckAndPushFailoverRules(changedDgID uint) { m.ScheduleAllRulePlans() }

func gormExprAdd(bytes uint64) interface{} {
	return gorm.Expr("traffic_used + ?", bytes)
}

// PushRulesForDeviceGroup 向指定设备组连接的所有物理节点实例推送最新规则列表
func (m *NodeManager) PushRulesForDeviceGroup(dgID uint) {
	wait := masterStage.lock.Begin()
	m.pushMu.Lock()
	wait.End()
	defer m.pushMu.Unlock()
	phase := masterStage.snapshot.Begin()
	input, err := loadPlanSnapshot(model.DB)
	phase.End()
	if err != nil {
		logrus.Error("读取计划快照失败，保留当前配置等待对账")
		m.deferRulePushWithError(dgID, "snapshot_unavailable")
		return
	}
	m.prunePlanNodes(input)
	selfGroup, exists := input.groups[dgID]
	if !exists {
		m.deferRulePushWithError(dgID, "plan_compile_unavailable")
		return
	}
	snapshotNodes := m.routeSnapshot()
	now := time.Now()
	type recipient struct {
		node    *ConnectedNode
		nodeKey string
		profile ConnectedNode
	}
	m.mu.Lock()
	m.ruleVersion++
	version := m.ruleVersion
	var recipients []recipient
	for _, n := range m.nodesByTokenLocked(selfGroup.Token) {
		if n.ID == dgID && n.Online {
			recipients = append(recipients, recipient{
				node:    n,
				nodeKey: m.nodeKeyLocked(n),
				profile: ConnectedNode{
					Token:           n.Token,
					InstanceID:      n.InstanceID,
					Name:            n.Name,
					PolicyVersion:   n.PolicyVersion,
					OutboundVersion: n.OutboundVersion,
					SecurityVersion: n.SecurityVersion,
					PlanVersion:     n.PlanVersion,
					PlanSession:     n.PlanSession,
					BootID:          n.BootID,
				},
			})
		}
	}
	m.mu.Unlock()
	if len(recipients) == 0 {
		return
	}
	for _, r := range recipients {
		phase = masterStage.compile.Begin()
		plan, compileErr := compileRulePlanForNodes(input, dgID, r.nodeKey, snapshotNodes, m.startedAt, now)
		phase.End()
		if compileErr != nil {
			m.deferRulePushWithError(dgID, "plan_compile_unavailable")
			continue
		}
		fingerprint := ""
		if plan.outbound != nil {
			fingerprint = plan.outbound.Fingerprint()
		}
		// Hashing, compatibility encoding and ACK index allocation never hold the
		// manager lock used by heartbeats, status reads and receipt acceptance.
		phase = masterStage.encode.Begin()
		data, digest, encodeErr := plan.encodeWirePayload(version, &r.profile)
		phase.End()
		expected := make(map[uint]bool, len(plan.rules))
		for _, item := range plan.rules {
			expected[item.ID] = true
		}
		m.mu.Lock()
		n := r.node
		if !m.isRegisteredLocked(n) || !n.Online {
			m.mu.Unlock()
			continue
		}
		if encodeErr != nil {
			n.rulesDirty = true
			n.PlanError = "plan_encoding_rejected"
			n.lastRulePush = time.Now()
			m.mu.Unlock()
			continue
		}
		n.expectedOutboundFingerprint = fingerprint
		if plan.tunnel != nil {
			n.lastSecurityPush = time.Now()
		}
		n.lastRulePush = time.Now()
		n.rulesDirty = false
		n.DesiredRuleVersion = version
		n.PlanPhase = "sent"
		n.PlanError = ""
		n.expectedPlanDigest = digest
		n.expectedRuleIDs = expected
		phase = masterStage.enqueue.Begin()
		sent := enqueueRuleSync(n, data)
		phase.End()
		if !sent {
			n.rulesDirty = true
		}
		m.mu.Unlock()
		if sent {
			logrus.Infof("成功向节点 [%s] (Instance: %s) 推送规则集 (共 %d 条)", r.profile.Name, r.profile.InstanceID, len(plan.rules))
		} else {
			logrus.Warnf("节点 [%s] (Instance: %s) 规则信道已满，触发重连对账", r.profile.Name, r.profile.InstanceID)
		}
	}

}

// PushRulesForForwardRule 向规则涉及的入口组以及链式出口的所有跳板节点推送规则
func (m *NodeManager) PushRulesForForwardRule(r *model.ForwardRule) {
	defer m.refreshTunnelPolicies()
	if r == nil {
		return
	}
	if r.DeviceGroupIn > 0 {
		m.PushRulesForDeviceGroup(uint(r.DeviceGroupIn))
	}
	if r.DeviceGroupOut > 0 {
		var outDG model.DeviceGroup
		if model.DB.Where("id = ?", r.DeviceGroupOut).First(&outDG).Error == nil {
			if outDG.IsChain() {
				var hops []model.ChainOutbound
				model.DB.Where("group_id = ?", outDG.ID).Find(&hops)
				for _, h := range hops {
					if h.ThisHop > 0 {
						m.PushRulesForDeviceGroup(uint(h.ThisHop))
					}
				}
			}
		}
	}
}

// GetNodeByToken 获取指定 Token 或实例键的首个在线节点快照（避免释放锁后与并发心跳/状态更新产生数据竞争）
func (m *NodeManager) GetNodeByToken(token string) (*ConnectedNode, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := m.findNodeByKeyLocked(token)
	if n == nil {
		return nil, false
	}
	return cloneConnectedNodeLocked(n), true
}

// GetNodesByToken 获取指定设备组 Token 下挂载的全部物理节点实例快照（有序）
func (m *NodeManager) GetNodesByToken(token string) []*ConnectedNode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.nodesByTokenLocked(token)
	out := make([]*ConnectedNode, 0, len(list))
	for _, n := range list {
		out = append(out, cloneConnectedNodeLocked(n))
	}
	return out
}

func cloneConnectedNodeLocked(n *ConnectedNode) *ConnectedNode {
	snap := *n
	snap.Conn = nil
	snap.SendChan = nil
	snap.expectedRuleIDs = nil
	snap.done = nil
	if n.Metrics.Host != nil {
		hostCopy := *n.Metrics.Host
		if len(hostCopy.CPUModels) > 0 {
			hostCopy.CPUModels = append([]string(nil), hostCopy.CPUModels...)
		}
		snap.Metrics.Host = &hostCopy
	}
	if len(n.RuleResults) > 0 {
		snap.RuleResults = append([]protocol.RuleApplyResult(nil), n.RuleResults...)
	}
	if n.Diagnostics != nil {
		d := *n.Diagnostics
		snap.Diagnostics = &d
	}
	return &snap
}

// GetNode 为 GetNodeByToken 别名
func (m *NodeManager) GetNode(token string) (*ConnectedNode, bool) {
	return m.GetNodeByToken(token)
}

// ExecuteLookingGlass 向指定在线节点实例下发拨测请求并等待返回 (支持 Context 取消传播)
func (m *NodeManager) ExecuteLookingGlass(ctx context.Context, key string, method string, target string, timeout time.Duration) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.RLock()
	node := m.findNodeByKeyLocked(key)
	online := node != nil && node.Online && node.Conn != nil
	m.mu.RUnlock()

	if !online {
		return "", fmt.Errorf("节点不在线或未建立长连接通道")
	}

	reqID := middleware.GenerateToken()
	respChan := make(chan protocol.LookingGlassRespPayload, 1)
	m.pendingLG.Store(reqID, pendingProbe{node: node, response: respChan})
	defer m.pendingLG.Delete(reqID)

	reqMsg := protocol.Message{
		Type: protocol.MsgTypeLookingGlassReq,
		Payload: protocol.LookingGlassReqPayload{
			ReqID:  reqID,
			Method: method,
			Target: target,
		},
	}
	bytes, err := json.Marshal(reqMsg)
	if err != nil {
		return "", err
	}

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case node.SendChan <- bytes:
	default:
		return "", fmt.Errorf("节点消息缓冲队列已满")
	}

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case response := <-respChan:
		if response.Error != "" {
			return "", fmt.Errorf("节点拨测失败: %s", response.Error)
		}
		return response.Output, nil
	case <-time.After(timeout):
		return "", fmt.Errorf("节点拨测执行超时")
	}
}

// SetNodeWeight 设置指定节点实例或设备组权重（任意权重变更均触发路由计划重下发）
func (m *NodeManager) SetNodeWeight(key string, weight int) {
	if weight < 0 {
		weight = 0
	} else if weight > 10 {
		weight = 10
	}
	changed := false
	if strings.Contains(key, "#") {
		prev, loaded := m.weights.Swap(key, weight)
		if !loaded || prev != weight {
			changed = true
		}
	} else {
		m.mu.RLock()
		nodes := m.nodesByTokenLocked(key)
		var targetInstKey string
		if len(nodes) > 0 && nodes[0].InstanceID != "" {
			for _, n := range nodes {
				if n.Online && n.InstanceID != "" {
					targetInstKey = n.InstanceKey()
					break
				}
			}
			if targetInstKey == "" {
				targetInstKey = nodes[0].InstanceKey()
			}
		}
		m.mu.RUnlock()
		if targetInstKey != "" {
			// 仅写入当前目标实例键，避免污染组级默认值导致后续新接入的物理机继承旧权重
			prevInst, loadedInst := m.weights.Swap(targetInstKey, weight)
			if !loadedInst || prevInst != weight {
				changed = true
			}
		} else {
			prev, loaded := m.weights.Swap(key, weight)
			if !loaded || prev != weight {
				changed = true
			}
		}
	}
	if changed {
		m.ScheduleAllRulePlans()
	}
}

// GetNodeWeight 获取指定节点权重 (默认为 1)
func (m *NodeManager) GetNodeWeight(key string) int {
	if val, ok := m.weights.Load(key); ok {
		if w, ok := val.(int); ok {
			return w
		}
	}
	if idx := strings.IndexByte(key, '#'); idx > 0 {
		if val, ok := m.weights.Load(key[:idx]); ok {
			if w, ok := val.(int); ok {
				return w
			}
		}
	}
	return 1
}

// KickNode 断开/移除指定节点实例（支持 bare Token 或 Token#InstanceID）
func (m *NodeManager) KickNode(key string) bool {
	m.mu.Lock()
	node := m.findNodeByKeyLocked(key)
	if node == nil {
		m.mu.Unlock()
		return false
	}
	node.Online = false
	delete(m.nodes, m.nodeKeyLocked(node))
	m.mu.Unlock()
	if node.Conn != nil {
		_ = node.Conn.Close()
	}
	m.CheckAndPushFailoverRules(node.ID)
	return true
}

// IsNodeOnline 判断指定 Token 的设备组当前是否至少有一个在线物理节点实例
func (m *NodeManager) IsNodeOnline(token string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	downThreshold := 30 * time.Second
	for _, node := range m.nodesByTokenLocked(token) {
		if node.Online && time.Since(node.LastSeen) < downThreshold {
			return true
		}
	}
	return false
}

// KickOfflineNodes 清理所有已离线的节点
func (m *NodeManager) KickOfflineNodes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for token, node := range m.nodes {
		if !node.Online || time.Since(node.LastSeen) > 30*time.Second {
			if node.Conn != nil {
				_ = node.Conn.Close()
			}
			delete(m.nodes, token)
			count++
		}
	}
	return count
}

// GetStatusList 获取所有节点的状态列表 (供后台、LookingGlass 与 tz.html / tz2.html 探针展示，支持 1:N 多物理节点实例)
func (m *NodeManager) GetStatusList(user *model.User) []interface{} {
	var dgs []model.DeviceGroup
	if err := model.DB.Find(&dgs).Error; err != nil {
		return []interface{}{}
	}
	offline := readOfflineSettings(context.Background())
	now := time.Now()
	result := make([]interface{}, 0, len(dgs))
	buildAdminServer := func(dg model.DeviceGroup, node *ConnectedNode, handle, displayName string, online bool) map[string]interface{} {
		var metrics protocol.SystemMetrics
		var probeIP netip.Addr
		var lastSeen, lastSync int64
		var version, hostname string
		var maintenance protocol.NodeMaintenance
		weight := m.GetNodeWeight(dg.Token)
		if node != nil {
			metrics, lastSeen, version, maintenance = node.Metrics, node.LastSeen.Unix(), node.Version, node.Maintenance
			hostname = node.Hostname
			if !node.lastRuleSync.IsZero() {
				lastSync = node.lastRuleSync.Unix()
			}
			probeIP = node.probeIP
			if !probeIP.IsValid() {
				probeIP = parseProbeIP(node.RemoteIP)
			}
			weight = m.GetNodeWeightForNode(node)
		}
		addressSource := "control"
		if !probeIP.IsValid() {
			probeIP, addressSource = parseProbeIP(dg.ConnectHost), "configured"
		}
		var ip4, ip6, geo4, geo6, scope4, scope6 string
		configuredAddress := ""
		if probeIP.Is4() {
			ip4 = probeIP.String()
			geo4, scope4 = probeRegion(probeIP)
		} else if probeIP.Is6() {
			ip6 = probeIP.String()
			geo6, scope6 = probeRegion(probeIP)
		} else {
			configuredAddress = strings.TrimSpace(dg.ConnectHost)
			addressSource = ""
		}
		var bootTime int64
		if metrics.Uptime > 0 && lastSeen > 0 && metrics.Uptime < uint64(lastSeen) {
			bootTime = lastSeen - int64(metrics.Uptime)
		}
		host := metrics.Host
		if host == nil {
			host = &protocol.ProbeHostMetrics{}
		}
		tcp, udp := host.TCPConnCount, host.UDPConnCount
		if !online {
			tcp, udp = nil, nil
		}
		unavailable := make([]string, 0, 7)
		if tcp == nil {
			unavailable = append(unavailable, "tcp_conn_count")
		}
		if udp == nil {
			unavailable = append(unavailable, "udp_conn_count")
		}
		if host.DiskUsed == nil {
			unavailable = append(unavailable, "disk_used")
		}
		if host.SwapUsed == nil {
			unavailable = append(unavailable, "swap_used")
		}
		if host.Load1 == nil {
			unavailable = append(unavailable, "load1", "load5", "load15")
		}
		if host.ProcessCount == nil {
			unavailable = append(unavailable, "process_count")
		}
		instanceID := ""
		if node != nil {
			instanceID = node.InstanceID
		}
		return map[string]interface{}{
			"handle":             handle,
			"instance_id":        instanceID,
			"name":               displayName,
			"online":             online,
			"is_online":          online,
			"remote_terminal":    online && maintenance.Terminal,
			"remote_update":      online && maintenance.Update,
			"last_seen":          lastSeen,
			"last_pull":          now.Unix(),
			"last_sync":          lastSync,
			"ip4":                ip4,
			"ip6":                ip6,
			"ip4_geo":            geo4,
			"ip6_geo":            geo6,
			"ip4_scope":          scope4,
			"ip6_scope":          scope6,
			"ip_source":          addressSource,
			"configured_address": configuredAddress,
			"weight":             weight,
			"system_info": map[string]interface{}{
				"hostname":         hostname,
				"boot_time":        bootTime,
				"mem_total":        metrics.MemTotal,
				"disk_total":       host.DiskTotal,
				"swap_total":       host.SwapTotal,
				"platform":         host.Platform,
				"platform_version": host.PlatformVersion,
				"arch":             host.Arch,
				"version":          version,
				"cpu":              append([]string{}, host.CPUModels...),
			},
			"system_state": map[string]interface{}{
				"uptime":              metrics.Uptime,
				"cpu":                 metrics.CPUPercent,
				"mem_used":            metrics.MemUsed,
				"swap_used":           host.SwapUsed,
				"disk_used":           host.DiskUsed,
				"load1":               host.Load1,
				"load5":               host.Load5,
				"load15":              host.Load15,
				"process_count":       host.ProcessCount,
				"net_in_speed":        metrics.NetDownSpeed,
				"net_out_speed":       metrics.NetUpSpeed,
				"net_in_transfer":     metrics.NetTotalDown,
				"net_out_transfer":    metrics.NetTotalUp,
				"tcp_conn_count":      tcp,
				"udp_conn_count":      udp,
				"metrics_unavailable": unavailable,
			},
		}
	}

	for _, dg := range dgs {
		// 在探针中隐藏：hide_status 为 1 (仅隐藏探针) 或 2 (全部隐藏) 时，探针接口中过滤该节点
		if !canViewDevice(user, dg) || (!user.Admin && dg.HideStatus == 1) {
			continue
		}

		downThreshold, _ := offline.durations(dg.ID, controlTimeout(dg.DownSec))
		nodeName := strings.TrimSpace(dg.Name)
		if nodeName == "" {
			nodeName = fmt.Sprintf("未命名节点 (#%d)", dg.ID)
		}

		m.mu.RLock()
		rawNodes := m.nodesByTokenLocked(dg.Token)
		snapshots := make([]*ConnectedNode, 0, len(rawNodes))
		for _, n := range rawNodes {
			snapshots = append(snapshots, cloneConnectedNodeLocked(n))
		}
		m.mu.RUnlock()

		multi := len(snapshots) > 1
		onlineCount := 0
		if !user.Admin {
			servers := make([]map[string]interface{}, 0, max(1, len(snapshots)))
			if len(snapshots) == 0 {
				servers = append(servers, map[string]interface{}{
					"handle": fmt.Sprintf("node-%d", dg.ID),
					"name":   nodeName,
					"online": false,
				})
			} else {
				for idx, n := range snapshots {
					isOn := n.Online && now.Sub(n.LastSeen) < downThreshold
					if isOn {
						onlineCount++
					}
					label := nodeName
					if multi {
						label = fmt.Sprintf("%s #%d", nodeName, idx+1)
					}
					servers = append(servers, map[string]interface{}{
						"handle": n.Handle(multi),
						"name":   label,
						"online": isOn,
					})
				}
			}
			result = append(result, map[string]interface{}{
				"id": dg.ID, "gid": dg.ID, "name": nodeName, "type": dg.Type,
				"gType": dg.FullType(), "online": onlineCount > 0, "display_num": onlineCount,
				"servers": servers,
			})
			continue
		}

		servers := make([]map[string]interface{}, 0, max(1, len(snapshots)))
		if len(snapshots) == 0 {
			servers = append(servers, buildAdminServer(dg, nil, fmt.Sprintf("node-%d", dg.ID), nodeName, false))
		} else {
			labelCounts := make(map[string]int, len(snapshots))
			baseLabels := make([]string, len(snapshots))
			for i, n := range snapshots {
				lbl := strings.TrimSpace(n.Hostname)
				if lbl == "" {
					ip := n.probeIP
					if !ip.IsValid() {
						ip = parseProbeIP(n.RemoteIP)
					}
					if ip.IsValid() {
						lbl = ip.String()
					} else if n.InstanceID != "" {
						lbl = n.InstanceID
					} else {
						lbl = fmt.Sprintf("#%d", i+1)
					}
				}
				baseLabels[i] = lbl
				labelCounts[lbl]++
			}
			for i, n := range snapshots {
				isOn := n.Online && now.Sub(n.LastSeen) < downThreshold
				if isOn {
					onlineCount++
				}
				displayName := nodeName
				if multi {
					lbl := baseLabels[i]
					if labelCounts[lbl] > 1 && n.InstanceID != "" {
						shortID := n.InstanceID
						if len(shortID) > 6 {
							shortID = shortID[:6]
						}
						lbl = fmt.Sprintf("%s · %s", lbl, shortID)
					}
					displayName = fmt.Sprintf("%s (%s)", nodeName, lbl)
				}
				servers = append(servers, buildAdminServer(dg, n, n.Handle(multi), displayName, isOn))
			}
		}

		result = append(result, map[string]interface{}{
			"id":           dg.ID,
			"gid":          dg.ID,
			"name":         nodeName,
			"type":         dg.Type,
			"gType":        dg.FullType(),
			"online":       onlineCount > 0,
			"traffic_used": dg.TrafficUsed,
			"display_num":  onlineCount,
			"servers":      servers,
		})
	}

	return result
}
