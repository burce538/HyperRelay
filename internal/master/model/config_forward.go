package model

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"hyperrelay/pkg/forwarder"
)

// TLSInboundEntry 规则的入口 TLS 卸载 / SNI 路由配置项（兼容 Nyanpass {"tls":[{"sni":"baidu.com","alpn":["http/1.1"]}]}）
type TLSInboundEntry struct {
	SNI  string   `json:"sni,omitempty"`
	ALPN []string `json:"alpn,omitempty"`
	Cert string   `json:"cert,omitempty"`
	Key  string   `json:"key,omitempty"`
}

// NormalizeTLSInboundSNI 归一化 SNI 匹配项（小写、去尾点；"*" 归一化为空字符串表示兜底通配）
func NormalizeTLSInboundSNI(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".")
	if s == "*" {
		return ""
	}
	return s
}

func validTLSInboundSNI(sni string) bool {
	if sni == "" {
		return true
	}
	if len(sni) > 255 || strings.ContainsAny(sni, " \t\r\n/\\:@") {
		return false
	}
	check := sni
	if strings.HasPrefix(check, "*.") {
		check = strings.TrimPrefix(check, "*.")
		if check == "" || !strings.Contains(check, ".") || strings.Contains(check, "*") {
			return false
		}
	} else if strings.Contains(check, "*") {
		return false
	}
	for _, r := range check {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// ParseTLSInboundList 解析并严格校验规则的 tls 字段。
// 返回 (entries, explicit, err)：explicit=true 表示请求显式传入了 tls（包含 false/[] 用于清空）。
func ParseTLSInboundList(raw interface{}) ([]TLSInboundEntry, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	if b, ok := raw.(bool); ok {
		if !b {
			return nil, true, nil
		}
		return []TLSInboundEntry{{}}, true, nil
	}
	var rawList []interface{}
	switch v := raw.(type) {
	case []interface{}:
		rawList = v
	case []TLSInboundEntry:
		out := make([]TLSInboundEntry, 0, len(v))
		for _, item := range v {
			rawList = append(rawList, map[string]interface{}{
				"sni": item.SNI, "alpn": item.ALPN, "cert": item.Cert, "key": item.Key,
			})
		}
		_ = out
	case map[string]interface{}:
		rawList = []interface{}{v}
	default:
		return nil, true, errors.New("TLS 入站配置格式无效，应为数组，例如 [{\"sni\":\"example.com\",\"alpn\":[\"http/1.1\"]}]")
	}
	if len(rawList) == 0 {
		return nil, true, nil
	}
	if len(rawList) > 32 {
		return nil, true, errors.New("单条规则最多配置 32 个 TLS 入站条目")
	}
	entries := make([]TLSInboundEntry, 0, len(rawList))
	seenSNI := make(map[string]bool, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]interface{})
		if !ok || m == nil {
			return nil, true, errors.New("TLS 入站条目必须是 JSON 对象")
		}
		var entry TLSInboundEntry
		if s, ok := m["sni"].(string); ok {
			entry.SNI = NormalizeTLSInboundSNI(s)
		} else if m["sni"] != nil {
			return nil, true, errors.New("TLS 入站 sni 必须是字符串")
		}
		if !validTLSInboundSNI(entry.SNI) {
			return nil, true, fmt.Errorf("TLS 入站 SNI 格式无效: %s", entry.SNI)
		}
		if seenSNI[entry.SNI] {
			label := entry.SNI
			if label == "" {
				label = "*"
			}
			return nil, true, fmt.Errorf("同一规则内存在重复的 TLS SNI: %s", label)
		}
		seenSNI[entry.SNI] = true

		if alpnRaw, exists := m["alpn"]; exists && alpnRaw != nil {
			switch av := alpnRaw.(type) {
			case []interface{}:
				for _, p := range av {
					ps, ok := p.(string)
					ps = strings.TrimSpace(ps)
					if !ok || ps == "" || len(ps) > 64 {
						return nil, true, errors.New("TLS 入站 alpn 项必须为非空字符串（最长 64 字符）")
					}
					entry.ALPN = append(entry.ALPN, ps)
				}
			case []string:
				for _, ps := range av {
					ps = strings.TrimSpace(ps)
					if ps == "" || len(ps) > 64 {
						return nil, true, errors.New("TLS 入站 alpn 项必须为非空字符串（最长 64 字符）")
					}
					entry.ALPN = append(entry.ALPN, ps)
				}
			case string:
				for _, part := range strings.Split(av, ",") {
					ps := strings.TrimSpace(part)
					if ps != "" {
						if len(ps) > 64 {
							return nil, true, errors.New("TLS 入站 alpn 项过长")
						}
						entry.ALPN = append(entry.ALPN, ps)
					}
				}
			default:
				return nil, true, errors.New("TLS 入站 alpn 必须是字符串数组")
			}
			if len(entry.ALPN) > 8 {
				return nil, true, errors.New("单个 TLS 入站条目最多配置 8 个 ALPN")
			}
		}

		if c, ok := m["cert"].(string); ok {
			entry.Cert = strings.TrimSpace(c)
		}
		if k, ok := m["key"].(string); ok {
			entry.Key = strings.TrimSpace(k)
		}
		if (entry.Cert == "") != (entry.Key == "") {
			return nil, true, errors.New("自定义 TLS 证书需同时提供 cert 与 key（留空则自动按 SNI 动态签发自签证书）")
		}
		if entry.Cert != "" {
			if len(entry.Cert) > 65536 || len(entry.Key) > 65536 {
				return nil, true, errors.New("自定义 TLS 证书或私钥超过 64 KiB 限制")
			}
			if _, err := tls.X509KeyPair([]byte(entry.Cert), []byte(entry.Key)); err != nil {
				return nil, true, fmt.Errorf("自定义 TLS 证书与私钥不匹配或格式无效: %w", err)
			}
		}
		entries = append(entries, entry)
	}
	return entries, true, nil
}

// ForwardRuleConfig 转发规则标准化配置结构体
type ForwardRuleConfig struct {
	TargetHost          string            `json:"target_host,omitempty"`
	TargetPort          int               `json:"target_port,omitempty"`
	Targets             []string          `json:"dest,omitempty"`
	DestPolicy          string            `json:"dest_policy,omitempty"`
	Protocol            string            `json:"protocol,omitempty"`
	AcceptProxyProtocol int               `json:"accept_proxy_protocol,omitempty"`
	ProxyProtocol       int               `json:"proxy_protocol,omitempty"`
	SpeedLimit          int64             `json:"speed_limit,omitempty"`
	IPLimit             int               `json:"ip_limit,omitempty"`
	ConnectionLimit     int64             `json:"connection_limit,omitempty"`
	TunnelType          string            `json:"tunnel_type,omitempty"`
	TLS                 []TLSInboundEntry `json:"tls,omitempty"`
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
	if tlsList, explicit, err := ParseTLSInboundList(m["tls"]); explicit && err == nil {
		cfg.TLS = tlsList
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
	if tlsRaw, hasTLS := req["tls"]; hasTLS {
		if tlsList, explicit, err := ParseTLSInboundList(tlsRaw); explicit && err == nil {
			c.TLS = tlsList
		}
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
		} else if destStrList, ok := rawDest.([]string); ok {
			for _, dStr := range destStrList {
				if strings.TrimSpace(dStr) != "" {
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
	if len(other.TLS) > 0 {
		c.TLS = append([]TLSInboundEntry(nil), other.TLS...)
	}
}
