package service

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDisconnectDoesNotRemoveReplacement(t *testing.T) {
	old := &ConnectedNode{Token: "test", Online: true}
	current := &ConnectedNode{Token: "test", Online: true}
	m := &NodeManager{nodes: map[string]*ConnectedNode{"test": current}}
	if m.disconnectNode(old) || !current.Online {
		t.Fatal("old connection changed replacement")
	}
	if !m.disconnectNode(current) || current.Online {
		t.Fatal("active disconnect was not recorded")
	}
	if m.disconnectNode(current) {
		t.Fatal("disconnect was not idempotent")
	}
	if controlTimeout(0) != 30*time.Second || controlTimeout(20) != 20*time.Second || controlTimeout(60) != 60*time.Second {
		t.Fatal("DownSec policy changed")
	}
}

func TestSecurityTokenRevocationClosesExistingControlConnection(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := controlUpgrader.Upgrade(w, r, nil)
		if e == nil {
			accepted <- conn
		}
	}))
	defer server.Close()
	client, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	conn := <-accepted
	defer conn.Close()
	revoked := &ConnectedNode{ID: 20, Token: "old", Online: true, Conn: conn}
	other := &ConnectedNode{ID: 30, Token: "other", Online: true}
	manager := &NodeManager{nodes: map[string]*ConnectedNode{"old": revoked, "other": other}}
	manager.DisconnectDeviceGroup(20)
	client.SetReadDeadline(time.Now().Add(time.Second))
	_, _, e = client.ReadMessage()
	var timeout net.Error
	if e == nil || (errors.As(e, &timeout) && timeout.Timeout()) || revoked.Online || !other.Online {
		t.Fatal("revocation failed or affected unrelated group")
	}
}

func TestFullRuleQueueClosesConnectionForReconciliation(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := controlUpgrader.Upgrade(w, r, nil)
		if err == nil {
			accepted <- c
		}
	}))
	defer s.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-accepted
	defer server.Close()
	node := &ConnectedNode{Conn: server, SendChan: make(chan []byte, 1)}
	if !enqueueRuleSync(node, []byte("old")) {
		t.Fatal("empty queue rejected update")
	}
	if enqueueRuleSync(node, []byte("latest")) {
		t.Fatal("full queue accepted update")
	}
	client.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := client.ReadMessage(); err == nil {
		t.Fatal("full queue did not close connection")
	}
}

func TestMissingRuleACKSchedulesLatestReconciliation(t *testing.T) {
	now := time.Now()
	node := &ConnectedNode{Token: "test", Online: true, DesiredRuleVersion: 2, ReportedRuleVersion: 1, lastRulePush: now}
	m := &NodeManager{nodes: map[string]*ConnectedNode{"test": node}}
	if m.reconciliationDue(node, now.Add(time.Second)) {
		t.Fatal("reconciliation ran before ACK budget")
	}
	if !m.reconciliationDue(node, now.Add(11*time.Second)) {
		t.Fatal("missing ACK was silently lost")
	}
	if m.reconciliationDue(node, now.Add(12*time.Second)) {
		t.Fatal("reconciliation was not throttled")
	}
	node.ReportedRuleVersion = 2
	if m.reconciliationDue(node, now.Add(time.Minute)) {
		t.Fatal("reported failure/success should await an explicit configuration retry")
	}
}

func TestDeferredConfigurationRemainsPendingUntilReconciled(t *testing.T) {
	node := &ConnectedNode{ID: 10, Token: "test", Online: true, DesiredRuleVersion: 2, ReportedRuleVersion: 2, AppliedRuleVersion: 2}
	m := &NodeManager{nodes: map[string]*ConnectedNode{"test": node}}
	m.deferRulePush(10)
	status, ok := m.GetRuleSyncStatus(10)
	if !ok || !status.Pending || status.AppliedVersion != 2 {
		t.Fatal("unpublished configuration reported as applied")
	}
	if !m.reconciliationDue(node, time.Now().Add(11*time.Second)) {
		t.Fatal("deferred configuration was not scheduled for retry")
	}
}
