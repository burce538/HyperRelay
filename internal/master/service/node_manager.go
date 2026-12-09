package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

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
	Name                        string `json:"name"`
	Hostname                    string `json:"-"`
	UDPSourceBind               bool   `json:"-"`
	Token                       string `json:"token"`
	Type                        string `json:"type"`
	RemoteIP                    string `json:"remote_ip"`
	probeIP                     netip.Addr
	Version                     string    `json:"version"`
	Online                      bool      `json:"online"`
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
	nodes           map[string]*ConnectedNode // Key: Token (UUID)
	pendingLG       sync.Map                  // map[string]pendingProbe
	weights         sync.Map                  // map[string]int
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

	// 3. 注册到在线节点池
	node := &ConnectedNode{
		ID:             dg.ID,
		TrafficVersion: authPayload.TrafficVersion, TrafficStream: authPayload.TrafficStream,
		Name:            dg.Name,
		Hostname:        strings.TrimSpace(authPayload.Hostname),
		Token:           token,
		Type:            dg.Type,
		RemoteIP:        remoteIP,
		probeIP:         parseProbeIP(clientIP),
		Version:         authPayload.Version,
		BootID:          authPayload.BootID,
		PolicyVersion:   authPayload.PolicyVersion,
		OutboundVersion: authPayload.OutboundVersion,
		Online:          true,
		LastSeen:        time.Now(),
		offlineGrace:    controlTimeout(dg.DownSec),
		Conn:            conn,
		SendChan:        make(chan []byte, 64),
		done:            make(chan struct{}),
	}
	if r.TLS != nil && authPayload.Maintenance != nil {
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
	m.mu.Lock()
	if len(m.nodes) >= maxPlanGroups && m.nodes[token] == nil {
		m.mu.Unlock()
		return
	}
	previous := m.nodes[token]
	m.nodes[token] = node
	m.mu.Unlock()
	if previous != nil && previous.Conn != nil {
		_ = previous.Conn.Close()
	}

	logrus.Infof("节点上线成功: [%s] (ID: %d, Type: %s, IP: %s)", dg.Name, dg.ID, dg.Type, remoteIP)

	defer func() {
		close(node.done)
		if m.disconnectNode(node) {
			logrus.Warnf("节点下线: [%s] (ID: %d)", dg.Name, dg.ID)
			m.CheckAndPushFailoverRules(dg.ID)
		}
	}()
	tunnelPolicy, policyErr := m.serverTunnelPolicy(dg, m.routeSnapshot())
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
		if m.nodes[node.Token] == node {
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
				if m.nodes[node.Token] == node {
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

// PushRulesForDeviceGroup 向指定设备组连接的所有节点推送最新规则列表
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
	phase = masterStage.compile.Begin()
	plan, err := compileRulePlan(input, dgID, m.routeSnapshot(), m.startedAt, time.Now())
	phase.End()
	if err != nil {
		m.deferRulePushWithError(dgID, "plan_compile_unavailable")
		return
	}
	type recipient struct {
		node    *ConnectedNode
		profile ConnectedNode
	}
	m.mu.Lock()
	m.ruleVersion++
	version := m.ruleVersion
	var recipients []recipient
	for _, n := range m.nodes {
		if n.ID == dgID && n.Online && n.Token == plan.self.Token {
			recipients = append(recipients, recipient{node: n, profile: ConnectedNode{Token: n.Token, Name: n.Name, PolicyVersion: n.PolicyVersion, OutboundVersion: n.OutboundVersion, SecurityVersion: n.SecurityVersion, PlanVersion: n.PlanVersion, PlanSession: n.PlanSession, BootID: n.BootID}})
		}
	}
	m.mu.Unlock()
	fingerprint := ""
	if plan.outbound != nil {
		fingerprint = plan.outbound.Fingerprint()
	}
	for _, r := range recipients {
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
		if m.nodes[r.profile.Token] != n || !n.Online {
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
			logrus.Infof("成功向节点 [%s] 推送规则集 (共 %d 条)", r.profile.Name, len(plan.rules))
		} else {
			logrus.Warnf("节点 [%s] 规则信道已满，触发重连对账", r.profile.Name)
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

// GetNodeByToken 获取指定 Token 的在线节点快照（避免释放锁后与并发心跳/状态更新产生数据竞争）
func (m *NodeManager) GetNodeByToken(token string) (*ConnectedNode, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, exists := m.nodes[token]
	if !exists || n == nil {
		return nil, false
	}
	return cloneConnectedNodeLocked(n), true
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

// ExecuteLookingGlass 向指定在线节点下发拨测请求并等待返回 (支持 Context 取消传播)
func (m *NodeManager) ExecuteLookingGlass(ctx context.Context, token string, method string, target string, timeout time.Duration) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.RLock()
	node, exists := m.nodes[token]
	online := exists && node.Online && node.Conn != nil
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

// SetNodeWeight 设置指定节点权重
func (m *NodeManager) SetNodeWeight(token string, weight int) {
	previous, _ := m.weights.Swap(token, weight)
	if (previous == 0) != (weight == 0) {
		m.ScheduleAllRulePlans()
	}
}

// GetNodeWeight 获取指定节点权重 (默认为 1)
func (m *NodeManager) GetNodeWeight(token string) int {
	if val, ok := m.weights.Load(token); ok {
		if w, ok := val.(int); ok {
			return w
		}
	}
	return 1
}

// KickNode 断开/移除指定节点
func (m *NodeManager) KickNode(token string) bool {
	m.mu.Lock()
	node, exists := m.nodes[token]
	if exists {
		node.Online = false
		delete(m.nodes, token)
	}
	m.mu.Unlock()
	if !exists {
		return false
	}
	if node.Conn != nil {
		_ = node.Conn.Close()
	}
	m.CheckAndPushFailoverRules(node.ID)
	return true
}

// IsNodeOnline 判断指定 Token 的节点当前是否处于在线连接状态
func (m *NodeManager) IsNodeOnline(token string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	node := m.nodes[token]
	if node == nil {
		return false
	}
	downThreshold := 30 * time.Second
	return node.Online && time.Since(node.LastSeen) < downThreshold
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

// GetStatusList 获取所有节点的状态列表 (供后台、LookingGlass 与 tz.html / tz2.html 探针展示)
func (m *NodeManager) GetStatusList(user *model.User) []interface{} {
	var dgs []model.DeviceGroup
	if err := model.DB.Find(&dgs).Error; err != nil {
		return []interface{}{}
	}
	offline := readOfflineSettings(context.Background())
	now := time.Now()
	result := make([]interface{}, 0, len(dgs))
	for _, dg := range dgs {
		// 在探针中隐藏：hide_status 为 1 (仅隐藏探针) 或 2 (全部隐藏) 时，探针接口中过滤该节点
		if !canViewDevice(user, dg) || (!user.Admin && dg.HideStatus == 1) {
			continue
		}

		downThreshold, _ := offline.durations(dg.ID, controlTimeout(dg.DownSec))

		online := false
		var metrics protocol.SystemMetrics
		var probeIP netip.Addr
		var lastSeen, lastSync int64
		var version, hostname string
		var maintenance protocol.NodeMaintenance
		m.mu.RLock()
		if node := m.nodes[dg.Token]; node != nil {
			online = node.Online && now.Sub(node.LastSeen) < downThreshold
			if user.Admin {
				metrics, lastSeen, version, maintenance = node.Metrics, node.LastSeen.Unix(), node.Version, node.Maintenance
				hostname = node.Hostname
				if !node.lastRuleSync.IsZero() {
					lastSync = node.lastRuleSync.Unix()
				}
				probeIP = node.probeIP
				if !probeIP.IsValid() {
					probeIP = parseProbeIP(node.RemoteIP)
				}
			}
		}
		m.mu.RUnlock()
		nodeName := strings.TrimSpace(dg.Name)
		if nodeName == "" {
			nodeName = fmt.Sprintf("未命名节点 (#%d)", dg.ID)
		}
		if !user.Admin {
			result = append(result, map[string]interface{}{
				"id": dg.ID, "gid": dg.ID, "name": nodeName, "type": dg.Type,
				"gType": dg.FullType(), "online": online, "display_num": 1,
				"servers": []map[string]interface{}{{"handle": fmt.Sprintf("node-%d", dg.ID), "name": nodeName, "online": online}},
			})
			continue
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
		server := map[string]interface{}{
			"handle":             fmt.Sprintf("node-%d", dg.ID),
			"name":               nodeName,
			"online":             online,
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
			"weight":             m.GetNodeWeight(dg.Token),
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

		result = append(result, map[string]interface{}{
			"id":           dg.ID,
			"gid":          dg.ID,
			"name":         nodeName,
			"type":         dg.Type,
			"gType":        dg.FullType(),
			"online":       online,
			"traffic_used": dg.TrafficUsed,
			"display_num":  1,
			"servers":      []map[string]interface{}{server},
		})
	}

	return result
}
