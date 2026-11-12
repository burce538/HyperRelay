package model

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"

	"hyperrelay/pkg/forwarder"
)

// ForwardRuleConfig 转发规则标准化配置结构体
type ForwardRuleConfig struct {
	TargetHost          string   `json:"target_host,omitempty"`
	TargetPort          int      `json:"target_port,omitempty"`
	Targets             []string `json:"dest,omitempty"`
	DestPolicy          string   `json:"dest_policy,omitempty"`
	Protocol            string   `json:"protocol,omitempty"`
	AcceptProxyProtocol int      `json:"accept_proxy_protocol,omitempty"`
	ProxyProtocol       int      `json:"proxy_protocol,omitempty"`
	SpeedLimit          int64    `json:"speed_limit,omitempty"`
	IPLimit             int      `json:"ip_limit,omitempty"`
	ConnectionLimit     int64    `json:"connection_limit,omitempty"`
	TunnelType          string   `json:"tunnel_type,omitempty"`
}

// GetParsedConfig 解析当前规则的 Config 字段并返回标准化配置
func (r *ForwardRule) GetParsedConfig() *ForwardRuleConfig {
	return ParseForwardRuleConfig(r.Config)
}

// ParseForwardRuleConfig 从任意格式的原始 Config (嵌套/转义/扁平) 中解析出标准 ForwardRuleConfig
func ParseForwardRuleConfig(raw string) *ForwardRuleConfig {
	cfg := &ForwardRuleConfig{
		Protocol:   "tcp",
		DestPolicy: "random",
	}

	if strings.TrimSpace(raw) == "" {
		return cfg
	}

	var m map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return cfg
	}

	// 循环解包多层嵌套或转义的 config
	for i := 0; i < 5; i++ {
		if m["dest"] != nil || m["dest_policy"] != nil || m["target_host"] != nil {
			break
		}
		if innerStr, ok := m["config"].(string); ok && innerStr != "" {
			var innerMap map[string]interface{}
			if err := json.Unmarshal([]byte(innerStr), &innerMap); err == nil {
				m = innerMap
				continue
			}
		}
		if innerMap, ok := m["config"].(map[string]interface{}); ok {
			m = innerMap
			continue
		}
		break
	}

	// 提取 Targets (dest / targets)
	var targets []string
	collectDest := func(val interface{}) {
		if destList, ok := val.([]interface{}); ok {
			for _, d := range destList {
				if dStr, ok := d.(string); ok && strings.TrimSpace(dStr) != "" {
					targets = append(targets, strings.TrimSpace(dStr))
				}
			}
		} else if dStrList, ok := val.([]string); ok {
			for _, d := range dStrList {
				if strings.TrimSpace(d) != "" {
					targets = append(targets, strings.TrimSpace(d))
				}
			}
		} else if dStr, ok := val.(string); ok && strings.TrimSpace(dStr) != "" {
			for _, l := range strings.Split(dStr, "\n") {
				l = strings.TrimSpace(l)
				if l != "" {
					targets = append(targets, l)
				}
			}
		}
	}

	if m["dest"] != nil {
		collectDest(m["dest"])
	}
	if len(targets) == 0 && m["targets"] != nil {
		collectDest(m["targets"])
	}

	for i := range targets {
		targets[i] = forwarder.NormalizeAddr(targets[i])
	}
	cfg.Targets = targets

	if th, ok := m["target_host"].(string); ok && th != "" {
		cfg.TargetHost = th
	}
	if tp, ok := m["target_port"].(float64); ok && tp > 0 {
		cfg.TargetPort = int(tp)
	}

	// 如果未指定 target_host/target_port，但有 targets，自动从首个目标提取
	if (cfg.TargetHost == "" || cfg.TargetPort == 0) && len(cfg.Targets) > 0 {
		h, p, err := net.SplitHostPort(cfg.Targets[0])
		if err == nil {
			cfg.TargetHost = h
			cfg.TargetPort, _ = strconv.Atoi(p)
		}
	}
	// 反之，如果指定了 target_host/target_port 但没有 targets，补充 targets
	if len(cfg.Targets) == 0 && cfg.TargetHost != "" && cfg.TargetPort > 0 {
		cfg.Targets = []string{net.JoinHostPort(cfg.TargetHost, strconv.Itoa(cfg.TargetPort))}
	}

	if p, ok := m["protocol"].(string); ok && p != "" {
		cfg.Protocol = p
	}
	if dp, ok := m["dest_policy"].(string); ok && dp != "" {
		cfg.DestPolicy = dp
	}
	if tt, ok := m["tunnel_type"].(string); ok && tt != "" {
		cfg.TunnelType = tt
	}
	if app, ok := m["accept_proxy_protocol"].(float64); ok {
		cfg.AcceptProxyProtocol = int(app)
	}
	if pp, ok := m["proxy_protocol"].(float64); ok {
		cfg.ProxyProtocol = int(pp)
	}
	if sl, ok := m["speed_limit"].(float64); ok && sl > 0 {
		cfg.SpeedLimit = int64(sl)
	}
	if il, ok := m["ip_limit"].(float64); ok && il > 0 {
		cfg.IPLimit = int(il)
	}
	if cl, ok := m["connection_limit"].(float64); ok && cl > 0 {
		cfg.ConnectionLimit = int64(cl)
	}

	return cfg
}

// ToJSON 将 ForwardRuleConfig 序列化为规范 JSON 字符串
func (c *ForwardRuleConfig) ToJSON() string {
	b, err := json.Marshal(c)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// MergeWithMap 将传入的请求字典增量合并到当前标准化配置中
func (c *ForwardRuleConfig) MergeWithMap(req map[string]interface{}) { c.mergeWithMap(req, 0) }
func (c *ForwardRuleConfig) mergeWithMap(req map[string]interface{}, depth int) {
	if req == nil || depth > 5 {
		return
	}

	// Merge only fields actually supplied by the caller. Parsing defaults
	// must not turn a limits-only update into a protocol/target-policy change.
	var nested map[string]interface{}
	if raw, ok := req["config"].(string); ok {
		_ = json.Unmarshal([]byte(raw), &nested)
	} else if raw, ok := req["config"].(map[string]interface{}); ok {
		nested = raw
	}
	if nested != nil {
		c.mergeWithMap(nested, depth+1)
	}

	// 扁平字段覆盖
	if th, ok := req["target_host"].(string); ok && th != "" {
		c.TargetHost = th
	}
	if tp, ok := req["target_port"].(float64); ok && tp > 0 {
		c.TargetPort = int(tp)
	}
	if pr, ok := req["protocol"].(string); ok && pr != "" {
		c.Protocol = pr
	}
	if dp, ok := req["dest_policy"].(string); ok && dp != "" {
		c.DestPolicy = dp
	}
	if tt, ok := req["tunnel_type"].(string); ok && tt != "" {
		c.TunnelType = tt
	}
	if app, ok := req["accept_proxy_protocol"].(float64); ok {
		c.AcceptProxyProtocol = int(app)
	}
	if pp, ok := req["proxy_protocol"].(float64); ok {
		c.ProxyProtocol = int(pp)
	}
	if sl, ok := req["speed_limit"].(float64); ok && sl >= 0 {
		c.SpeedLimit = int64(sl)
	}
	if il, ok := req["ip_limit"].(float64); ok && il >= 0 {
		c.IPLimit = int(il)
	}
	if cl, ok := req["connection_limit"].(float64); ok && cl >= 0 {
		c.ConnectionLimit = int64(cl)
	}

	if req["dest"] != nil {
		rawDest := req["dest"]
		var targets []string
		if destList, ok := rawDest.([]interface{}); ok {
			for _, d := range destList {
				if dStr, ok := d.(string); ok && strings.TrimSpace(dStr) != "" {
					targets = append(targets, forwarder.NormalizeAddr(strings.TrimSpace(dStr)))
				}
			}
		} else if dStr, ok := rawDest.(string); ok && strings.TrimSpace(dStr) != "" {
			for _, l := range strings.Split(dStr, "\n") {
				l = strings.TrimSpace(l)
				if l != "" {
					targets = append(targets, forwarder.NormalizeAddr(l))
				}
			}
		}
		if len(targets) > 0 {
			c.Targets = targets
			if req["target_host"] == nil {
				h, p, err := net.SplitHostPort(targets[0])
				if err == nil {
					c.TargetHost = h
					c.TargetPort, _ = strconv.Atoi(p)
				}
			}
		}
	}
}

func (c *ForwardRuleConfig) overlayWith(other *ForwardRuleConfig) {
	if other == nil {
		return
	}
	if other.TargetHost != "" {
		c.TargetHost = other.TargetHost
	}
	if other.TargetPort > 0 {
		c.TargetPort = other.TargetPort
	}
	if len(other.Targets) > 0 {
		c.Targets = other.Targets
	}
	if other.Protocol != "" {
		c.Protocol = other.Protocol
	}
	if other.DestPolicy != "" {
		c.DestPolicy = other.DestPolicy
	}
	if other.AcceptProxyProtocol > 0 {
		c.AcceptProxyProtocol = other.AcceptProxyProtocol
	}
	if other.ProxyProtocol > 0 {
		c.ProxyProtocol = other.ProxyProtocol
	}
	if other.SpeedLimit > 0 {
		c.SpeedLimit = other.SpeedLimit
	}
	if other.IPLimit > 0 {
		c.IPLimit = other.IPLimit
	}
	if other.ConnectionLimit > 0 {
		c.ConnectionLimit = other.ConnectionLimit
	}
	if other.TunnelType != "" {
		c.TunnelType = other.TunnelType
	}
}
