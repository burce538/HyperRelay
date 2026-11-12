package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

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
	TrafficVersion              int       `json:"-"`
	TrafficStream               string    `json:"-"`
	ID                          uint      `json:"id"`
	Name                        string    `json:"name"`
	Token                       string    `json:"token"`
	Type                        string    `json:"type"`
	RemoteIP                    string    `json:"remote_ip"`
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
	BootID                      string                  `json:"-"`
	PolicyVersion               int                     `json:"-"`
	OutboundVersion             int                     `json:"-"`
	Outbound                    protocol.OutboundStatus `json:"-"`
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
	pendingLG       sync.Map                  // map[string]chan string
	weights         sync.Map                  // map[string]int
	ruleVersion     uint64
}

var GlobalNodeManager = &NodeManager{
	nodes:     make(map[string]*ConnectedNode),
	startedAt: time.Now(),
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// HandleWebSocketConnection 处理节点端长连接握手与控制信道
func (m *NodeManager) HandleWebSocketConnection(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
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
		Token:           token,
		Type:            dg.Type,
		RemoteIP:        remoteIP,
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
						if valid[item.RuleID] {
							GlobalTrafficAggregator.RecordTraffic(item.RuleID, dg.ID, item.Bytes)
						}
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
					if ch, ok := chVal.(chan string); ok {
						output := respPayload.Output
						if respPayload.Error != "" && output == "" {
							output = "拨测出错: " + respPayload.Error
						}
						select {
						case ch <- output:
						default:
						}
					}
				}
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

// GetNodeByToken 获取指定 Token 的在线节点
func (m *NodeManager) GetNodeByToken(token string) (*ConnectedNode, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, exists := m.nodes[token]
	return n, exists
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
	m.mu.RUnlock()

	if !exists || !node.Online || node.Conn == nil {
		return "", fmt.Errorf("节点不在线或未建立长连接通道")
	}

	reqID := fmt.Sprintf("lg-%d", time.Now().UnixNano())
	respChan := make(chan string, 1)
	m.pendingLG.Store(reqID, respChan)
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
	case output := <-respChan:
		return output, nil
	case <-time.After(timeout):
		return "", fmt.Errorf("节点拨测执行超时")
	}
}

// SetNodeWeight 设置指定节点权重
func (m *NodeManager) SetNodeWeight(token string, weight int) {
	m.weights.Store(token, weight)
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
func (m *NodeManager) GetStatusList() []interface{} {
	var dgs []model.DeviceGroup
	if err := model.DB.Find(&dgs).Error; err != nil {
		return []interface{}{}
	}
	offline := readOfflineSettings(context.Background())
	m.mu.RLock()
	defer m.mu.RUnlock()

	now := time.Now().Unix()
	result := make([]interface{}, 0, len(dgs))
	for _, dg := range dgs {
		// 在探针中隐藏：hide_status 为 1 (仅隐藏探针) 或 2 (全部隐藏) 时，探针接口中过滤该节点
		if dg.HideStatus == 1 || dg.HideStatus == 2 {
			continue
		}

		downThreshold, _ := offline.durations(dg.ID, controlTimeout(dg.DownSec))

		online := false
		var metrics protocol.SystemMetrics
		remoteIP := dg.ConnectHost
		var lastSeen int64
		var version string
		if node := m.nodes[dg.Token]; node != nil {
			online = node.Online && time.Since(node.LastSeen) < downThreshold
			metrics = node.Metrics
			lastSeen = node.LastSeen.Unix()
			version = node.Version
			if host, _, err := net.SplitHostPort(node.RemoteIP); err == nil {
				remoteIP = host
			} else if node.RemoteIP != "" {
				remoteIP = node.RemoteIP
			}
		}
		ip4, ip6 := remoteIP, ""
		if ip := net.ParseIP(remoteIP); ip != nil && ip.To4() == nil {
			ip4, ip6 = "", remoteIP
		}
		var bootTime int64
		if metrics.Uptime > 0 && lastSeen > 0 && metrics.Uptime < uint64(lastSeen) {
			bootTime = lastSeen - int64(metrics.Uptime)
		}
		host := metrics.Host
		if host == nil {
			host = &protocol.ProbeHostMetrics{}
		}
		unavailable := []string{"tcp_conn_count", "udp_conn_count"}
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
		nodeName := strings.TrimSpace(dg.Name)
		if nodeName == "" {
			nodeName = fmt.Sprintf("未命名节点 (#%d)", dg.ID)
		}

		servers := []map[string]interface{}{{
			"handle":    fmt.Sprintf("node-%d", dg.ID),
			"name":      nodeName,
			"online":    online,
			"last_seen": lastSeen,
			"last_pull": now,
			"ip4":       ip4,
			"ip6":       ip6,
			"ip4_geo":   "",
			"ip6_geo":   "",
			"weight":    m.GetNodeWeight(dg.Token),
			"system_info": map[string]interface{}{
				"hostname":         nodeName,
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
				"tcp_conn_count":      nil,
				"udp_conn_count":      nil,
				"metrics_unavailable": unavailable,
			},
		}}

		result = append(result, map[string]interface{}{
			"id":           dg.ID,
			"gid":          dg.ID,
			"name":         nodeName,
			"type":         dg.Type,
			"gType":        dg.FullType(),
			"online":       online,
			"traffic_used": dg.TrafficUsed,
			"display_num":  len(servers),
			"servers":      servers,
		})
	}

	return result
}

// HandleStatusWsPull 处理 tz2.html 探针 WebSocket 拉取通道
func (m *NodeManager) HandleStatusWsPull(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		logrus.Errorf("tz2 status_ws_pull upgrade error: %v", err)
		return
	}
	defer conn.Close()

	for {
		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			break
		}
		_ = msgBytes
		statusList := m.GetStatusList()
		respBytes, _ := json.Marshal(statusList)
		if err := conn.WriteMessage(websocket.TextMessage, respBytes); err != nil {
			break
		}
	}
}

// HandleStatusWs 处理 tz.html 探针 WebSocket 实时通道
func (m *NodeManager) HandleStatusWs(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		logrus.Errorf("tz status_ws upgrade error: %v", err)
		return
	}
	defer conn.Close()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	// 首帧推送
	statusList := m.GetStatusList()
	respBytes, _ := json.Marshal(statusList)
	if err := conn.WriteMessage(websocket.TextMessage, respBytes); err != nil {
		return
	}

	for range ticker.C {
		statusList := m.GetStatusList()
		respBytes, _ := json.Marshal(statusList)
		if err := conn.WriteMessage(websocket.TextMessage, respBytes); err != nil {
			break
		}
	}
}
