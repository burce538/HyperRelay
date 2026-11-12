package agent

import (
	"context"
	"net"
	"hyperrelay/pkg/protocol"
	"strconv"
	"testing"
)

func TestOutboundPolicyGenerationAndFailClosed(t *testing.T) {
	a := &Agent{ctx: context.Background(), portMgr: NewPortManager()}
	defer a.finishOutbound()
	direct := protocol.OutboundPolicy{}
	a.applyOutboundPolicy(direct)
	first := *a.outboundSnapshot()
	a.applyOutboundPolicy(direct)
	if *a.outboundSnapshot() != first {
		t.Fatal("same config changed generation")
	}
	a.applyOutboundPolicy(protocol.OutboundPolicy{Type: "http", Link: "invalid"})
	status := a.outboundSnapshot()
	if status.Generation != first.Generation+1 || status.Error == "" {
		t.Fatal(status)
	}
	c, e := a.dialOutbound("tcp", "127.0.0.1:9")
	if c != nil || e == nil {
		t.Fatal("invalid configuration fell back to direct")
	}
}

func TestOutboundRouteFailureClosesOldDirectWithoutRollback(t *testing.T) {
	for _, mode := range []string{"route", "missing_tunnel", "unknown_tunnel", "invalid_proxy", "uri_target"} {
		t.Run(mode, func(t *testing.T) {
			listener, _ := net.Listen("tcp", "127.0.0.1:0")
			port := listener.Addr().(*net.TCPAddr).Port
			listener.Close()
			pm := NewPortManager()
			defer pm.CloseAll()
			item := protocol.RuleItem{ID: 1, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: 9, Protocol: "tcp"}
			if pm.SyncRules([]protocol.RuleItem{item})[0].State != "running" {
				t.Fatal("initial direct rule failed")
			}
			switch mode {
			case "route":
				item.RouteError = "egress unavailable"
			case "missing_tunnel":
				item.TunnelType = "quic"
			case "unknown_tunnel":
				item.TunnelType = "unknown"
				item.TunnelAddr = "127.0.0.1:28888"
			case "invalid_proxy":
				item.OutboundType = "http"
				item.OutboundConfig = "invalid"
			case "uri_target":
				item.TargetHost = "http://127.0.0.1"
			}
			result := pm.SyncRules([]protocol.RuleItem{item})[0]
			if result.State != "failed" || result.RolledBack || result.ActivePort != 0 {
				t.Fatal(result)
			}
			c, e := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if e == nil {
				c.Close()
				t.Fatal("old direct listener retained")
			}
		})
	}
}
