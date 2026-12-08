package service

import (
	"encoding/json"
	"testing"
	"time"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
)

func TestProbeAddressNormalizesFamiliesAndScopes(t *testing.T) {
	for _, tt := range []struct {
		input, wantIP, wantScope, wantCountry string
	}{
		{"[::ffff:192.168.10.8]:65535", "192.168.10.8", "private", ""},
		{"[fe80::1%eth0]:1234", "fe80::1", "link_local", ""},
		{"100.64.0.20", "100.64.0.20", "private", ""},
		{"127.0.0.1:9", "127.0.0.1", "loopback", ""},
		{"[2001:4860:4860::8888]:443", "2001:4860:4860::8888", "public", "CA"},
		{"node.example:443", "invalid IP", "", ""},
	} {
		ip := parseProbeIP(tt.input)
		country, scope := probeRegion(ip)
		if ip.String() != tt.wantIP || country != tt.wantCountry || scope != tt.wantScope {
			t.Errorf("%q produced IP %s, scope %q and country %q", tt.input, ip, scope, country)
		}
	}
}

func TestProbeStatusOnlyExposesCurrentCountsToAdmin(t *testing.T) {
	db := setupBatchTestDB(t)
	group := model.DeviceGroup{Type: model.DGTypeOutboundBySite, Name: "probe", Token: "probe-token", ConnectHost: "8.8.8.8:443"}
	if err := db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	zero := uint64(0)
	node := &ConnectedNode{Online: true, LastSeen: time.Now(), RemoteIP: "192.168.0.10:34567",
		Metrics: protocol.SystemMetrics{Host: &protocol.ProbeHostMetrics{TCPConnCount: &zero}}}
	manager := &NodeManager{nodes: map[string]*ConnectedNode{group.Token: node}}
	status := func(admin bool) map[string]any {
		t.Helper()
		encoded, err := json.Marshal(manager.GetStatusList(&model.User{Admin: admin}))
		if err != nil {
			t.Fatal(err)
		}
		var rows []struct{ Servers []map[string]any }
		if err := json.Unmarshal(encoded, &rows); err != nil || len(rows) != 1 || len(rows[0].Servers) != 1 {
			t.Fatalf("invalid status %s: %v", encoded, err)
		}
		return rows[0].Servers[0]
	}
	server := status(true)
	state := server["system_state"].(map[string]any)
	if server["ip4_scope"] != "private" || state["tcp_conn_count"] != float64(0) || state["udp_conn_count"] != nil {
		t.Fatalf("unexpected admin status: %v", server)
	}
	if ordinary := status(false); len(ordinary) != 3 {
		t.Fatalf("unexpected ordinary-user fields: %v", ordinary)
	}
	node.Online = false
	if state := status(true)["system_state"].(map[string]any); state["tcp_conn_count"] != nil {
		t.Fatalf("offline measurements must be unavailable: %v", state)
	}
	delete(manager.nodes, group.Token)
	if configured := status(true); configured["ip4_geo"] != "US" || configured["ip_source"] != "configured" {
		t.Fatalf("configured literal address did not resolve: %v", configured)
	}
}
