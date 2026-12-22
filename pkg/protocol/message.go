package protocol

import "hyperrelay/pkg/diagnostics"

type MsgType string

const (
	MsgTypeAuth             MsgType = "auth"
	MsgTypeAuthResp         MsgType = "auth_resp"
	MsgTypeHeartbeat        MsgType = "heartbeat"
	MsgTypeRuleSync         MsgType = "rule_sync"
	MsgTypeRuleReport       MsgType = "rule_report"
	MsgTypeTrafficAck       MsgType = "traffic_ack"
	MsgTypeRuleSyncAck      MsgType = "rule_sync_ack"
	MsgTypeLookingGlassReq  MsgType = "looking_glass_req"
	MsgTypeLookingGlassResp MsgType = "looking_glass_resp"
)

// LookingGlassReqPayload 节点网络拨测请求载荷
type LookingGlassReqPayload struct {
	ReqID  string `json:"req_id"`
	Method string `json:"method"`
	Target string `json:"target"`
}

// LookingGlassRespPayload 节点网络拨测响应载荷
type LookingGlassRespPayload struct {
	ReqID  string `json:"req_id"`
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
}

// Message 基础双向 WebSocket 消息封装
type Message struct {
	Type    MsgType     `json:"type"`
	Payload interface{} `json:"payload"`
}

// AuthPayload 节点鉴权载荷
type AuthPayload struct {
	Maintenance         *NodeMaintenance `json:"maintenance,omitempty"`
	PlanVersion         int              `json:"plan_version,omitempty"`
	PlanCapabilities    []string         `json:"plan_capabilities,omitempty"`
	SecurityVersion     int              `json:"security_version,omitempty"`
	TargetPolicyVersion int              `json:"target_policy_version,omitempty"`
	TunnelPublicKey     string           `json:"tunnel_public_key,omitempty"`
	Token               string           `json:"token"`
	Version             string           `json:"version"`
	IsOutbound          bool             `json:"is_outbound"`
	TunnelPort          int              `json:"tunnel_port,omitempty"`
	PublicAddr          string           `json:"public_addr,omitempty"`
	Hostname            string           `json:"hostname"`
	BootID              string           `json:"boot_id,omitempty"`
	PolicyVersion       int              `json:"policy_version,omitempty"`
	OutboundVersion     int              `json:"outbound_version,omitempty"`
	OutboundStatus      *OutboundStatus  `json:"outbound_status,omitempty"`
	TrafficVersion      int              `json:"traffic_version,omitempty"`
	TrafficStream       string           `json:"traffic_stream,omitempty"`
}

// AuthRespPayload 鉴权响应
type AuthRespPayload struct {
	TrafficOwner          string          `json:"traffic_owner,omitempty"`
	TrafficAppliedThrough uint64          `json:"traffic_applied_through,omitempty"`
	PlanVersion           int             `json:"plan_version,omitempty"`
	PlanSession           string          `json:"plan_session,omitempty"`
	PlanCapabilities      []string        `json:"plan_capabilities,omitempty"`
	TunnelPolicy          *TunnelPolicy   `json:"tunnel_policy,omitempty"`
	Success               bool            `json:"success"`
	Message               string          `json:"message"`
	NodeID                uint            `json:"node_id"`
	Name                  string          `json:"name"`
	ControlTimeoutSeconds int             `json:"control_timeout_seconds,omitempty"`
	OutboundPolicy        *OutboundPolicy `json:"outbound_policy,omitempty"`
	TrafficVersion        int             `json:"traffic_version,omitempty"`
}

// SystemMetrics 节点硬件与实时状态监控指标
type SystemMetrics struct {
	CPUPercent   float64           `json:"cpu_percent"`
	MemPercent   float64           `json:"mem_percent"`
	MemTotal     uint64            `json:"mem_total"`
	MemUsed      uint64            `json:"mem_used"`
	NetUpSpeed   uint64            `json:"net_up_speed"`   // 实时上传速率 (B/s)
	NetDownSpeed uint64            `json:"net_down_speed"` // 实时下载速率 (B/s)
	NetTotalUp   uint64            `json:"net_total_up"`   // 累计上传 (B)
	NetTotalDown uint64            `json:"net_total_down"` // 累计下载 (B)
	Uptime       uint64            `json:"uptime"`         // 系统开机时间 (秒)
	Host         *ProbeHostMetrics `json:"host,omitempty"`
}

// Optional measurements let older agents and failed probes report unavailable
// values without presenting placeholders as measured data.
type ProbeHostMetrics struct {
	DiskTotal       *uint64  `json:"disk_total,omitempty"`
	DiskUsed        *uint64  `json:"disk_used,omitempty"`
	SwapTotal       *uint64  `json:"swap_total,omitempty"`
	SwapUsed        *uint64  `json:"swap_used,omitempty"`
	Load1           *float64 `json:"load1,omitempty"`
	Load5           *float64 `json:"load5,omitempty"`
	Load15          *float64 `json:"load15,omitempty"`
	ProcessCount    *int     `json:"process_count,omitempty"`
	TCPConnCount    *uint64  `json:"tcp_conn_count,omitempty"`
	UDPConnCount    *uint64  `json:"udp_conn_count,omitempty"`
	Platform        string   `json:"platform,omitempty"`
	PlatformVersion string   `json:"platform_version,omitempty"`
	Arch            string   `json:"arch,omitempty"`
	CPUModels       []string `json:"cpu_models,omitempty"`
}

// HeartbeatPayload 心跳包
type HeartbeatPayload struct {
	Diagnostics *diagnostics.Snapshot `json:"diagnostics,omitempty"`
	Metrics     SystemMetrics         `json:"metrics"`
	Time        int64                 `json:"time"`
}

type PolicyLimits struct {
	SpeedLimit      int64 `json:"speed_limit"` // Bytes/second, never Mbps.
	IPLimit         int   `json:"ip_limit"`
	ConnectionLimit int64 `json:"connection_limit"`
}

// TunnelEndpoint 出口设备组中单个物理节点实例的隧道端点
type TunnelEndpoint struct {
	Addr    string `json:"addr"`
	PeerKey string `json:"peer_key"`
	Epoch   string `json:"epoch,omitempty"`
	Weight  int    `json:"weight"` // 1..10
}

// TLSInboundConfig 节点入口 TLS 卸载与 SNI 路由配置
type TLSInboundConfig struct {
	SNI  string   `json:"sni,omitempty"`
	ALPN []string `json:"alpn,omitempty"`
	Cert string   `json:"cert,omitempty"`
	Key  string   `json:"key,omitempty"`
}

// RuleItem 节点端接收的单条转发规则
type RuleItem struct {
	TunnelPeerKey       string             `json:"tunnel_peer_key,omitempty"`
	RouteError          string             `json:"route_error,omitempty"`
	Relay               bool               `json:"relay,omitempty"`
	UserID              int64              `json:"user_id,omitempty"`
	UserLimits          PolicyLimits       `json:"user_limits"`
	ID                  uint               `json:"id"`
	Name                string             `json:"name"`
	ListenPort          int                `json:"listen_port"`
	PublicPort          int                `json:"public_port,omitempty"`
	TLSInbound          []TLSInboundConfig `json:"tls_inbound,omitempty"`
	TargetHost          string             `json:"target_host"`
	TargetPort          int              `json:"target_port"`
	Protocol            string           `json:"protocol"` // "tcp", "udp", "all"
	SpeedLimit          int64            `json:"speed_limit"`
	IPLimit             int              `json:"ip_limit,omitempty"`
	ConnectionLimit     int64            `json:"connection_limit,omitempty"`
	Targets             []string         `json:"targets,omitempty"`               // 多目标地址列表 (支持 IPv4, IPv6, 域名)
	DestPolicy          string           `json:"dest_policy,omitempty"`           // 负载均衡策略: "random", "round", "least_load", "ip_hash", "failover"
	AcceptProxyProtocol int              `json:"accept_proxy_protocol,omitempty"` // 0=关闭, 1=开启 (TCP)
	ProxyProtocol       int              `json:"proxy_protocol,omitempty"`        // 0=关闭, 1=v1, 2=v2(tcp+udp), 3=v2(tcp)
	UDPSourceBind       bool             `json:"udp_source_bind,omitempty"`
	Paused              bool             `json:"paused"`
	TunnelType          string           `json:"tunnel_type,omitempty"` // "quic", "smux", "direct"
	TunnelEpoch         string           `json:"tunnel_epoch,omitempty"`
	TunnelAddr          string           `json:"tunnel_addr,omitempty"`     // 出口隧道监听地址 (例如 "1.2.3.4:28888")
	TunnelBackends      []TunnelEndpoint `json:"tunnel_backends,omitempty"` // 1:N 多出口节点加权端点列表
	OutboundType        string           `json:"outbound_type,omitempty"`   // "direct", "socks5", "shadowsocks", "trojan", "http"
	OutboundConfig      string           `json:"outbound_config,omitempty"` // 出站代理 URL 链接 (例如 "socks5://user:pass@1.1.1.1:1080")
}

// RuleSyncPayload 规则下发同步包
type RuleSyncPayload struct {
	Plan           *PlanMetadata   `json:"plan,omitempty"`
	TunnelPolicy   *TunnelPolicy   `json:"tunnel_policy,omitempty"`
	OutboundPolicy *OutboundPolicy `json:"outbound_policy,omitempty"`
	Version        uint64          `json:"version,omitempty"`
	Rules          []RuleItem      `json:"rules"`
}

type RuleApplyResult struct {
	RuleID     uint   `json:"rule_id"`
	State      string `json:"state"` // running, paused, failed
	Error      string `json:"error,omitempty"`
	ActivePort int    `json:"active_port,omitempty"`
	RolledBack bool   `json:"rolled_back,omitempty"`
}

type RuleSyncAckPayload struct {
	Plan           *PlanReceipt      `json:"plan,omitempty"`
	TunnelStatus   *TunnelStatus     `json:"tunnel_status,omitempty"`
	OutboundStatus *OutboundStatus   `json:"outbound_status,omitempty"`
	Version        uint64            `json:"version"`
	Results        []RuleApplyResult `json:"results"`
}

// TrafficStatItem 规则流量消耗上报项
type TrafficStatItem struct {
	RuleID uint   `json:"rule_id"`
	Bytes  uint64 `json:"bytes"`
}

// RuleReportPayload 流量上报包
type RuleReportPayload struct {
	Stream   string            `json:"stream,omitempty"`
	Sequence uint64            `json:"sequence,omitempty"`
	Stats    []TrafficStatItem `json:"stats"`
}

type TrafficAckPayload struct {
	Receipt        string `json:"receipt,omitempty"`
	AppliedThrough uint64 `json:"applied_through,omitempty"`
	Stream         string `json:"stream"`
	Sequence       uint64 `json:"sequence"`
	Rejected       []uint `json:"rejected,omitempty"`
}
