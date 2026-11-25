package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/wsutil"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

func (a *Agent) connectAndRun() error {
	authSpan := a.authTiming.Begin()
	authEnded := false
	defer func() {
		if !authEnded {
			authSpan.End()
		}
	}()
	if err := validateControlTrust(a.cfg.MasterURL, a.cfg.TrustPrivateNetwork); err != nil {
		return err
	}

	a.authenticated = false
	conn, err := a.dialControl()
	if err != nil {
		return err
	}
	conn.SetReadLimit(protocol.MaxControlBytes)
	connCtx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	defer a.security.Disconnected()

	a.writeMu.Lock()
	a.conn = conn
	a.writeMu.Unlock()
	defer func() {
		a.writeMu.Lock()
		defer a.writeMu.Unlock()
		if a.conn == conn {
			_ = conn.Close()
			a.conn = nil
		}
	}()

	auth, err := a.exchangeControlAuth(conn)
	if err != nil {
		return err
	}
	if !auth.Success {
		logrus.Errorf("鉴权失败: %s", auth.Message)
		time.Sleep(5 * time.Second)
		return nil
	}
	plan, err := a.prepareControlSession(auth)
	if err != nil {
		return err
	}
	a.authenticated = true
	authSpan.End()
	authEnded = true

	refresh := configureControlKeepalive(conn, auth.ControlTimeoutSeconds)
	go func() { <-connCtx.Done(); _ = conn.Close() }()
	logrus.Infof("鉴权成功！已接入主控，节点名称: [%s] (ID: %d)", auth.Name, auth.NodeID)
	if err := a.startOutboundServers(); err != nil {
		return err
	}

	go a.runControlReports(connCtx, conn)
	return a.readControlMessages(connCtx, conn, plan, refresh)
}

func (a *Agent) dialControl() (*websocket.Conn, error) {
	master := strings.TrimRight(a.cfg.MasterURL, "/")
	u, err := url.Parse(master + "/api/v1/client/ws")
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	logrus.Infof("正在连接主控: %s ...", master)
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	conn, _, err := wsutil.DialContext(ctx, u.String())
	return conn, err
}

func (a *Agent) exchangeControlAuth(conn *websocket.Conn) (protocol.AuthRespPayload, error) {
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	hostname, _ := os.Hostname()
	payload := protocol.AuthPayload{
		PlanVersion:         protocol.PlanSchema,
		PlanCapabilities:    protocol.PlanCapabilities(),
		SecurityVersion:     1,
		TargetPolicyVersion: 1,
		TunnelPublicKey:     a.identity.PublicKey(),
		Token:               a.cfg.Token,
		Version:             a.cfg.Version,
		IsOutbound:          a.cfg.IsOutbound,
		Hostname:            hostname,
		BootID:              a.bootID,
		PolicyVersion:       1,
		OutboundVersion:     1,
		OutboundStatus:      a.outboundSnapshot(),
		TrafficVersion:      2,
		TrafficStream:       a.traffic.stream(),
	}
	var auth protocol.AuthRespPayload
	if err := a.sendControl(conn, protocol.MsgTypeAuth, payload); err != nil {
		return auth, err
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		return auth, err
	}
	var response protocol.Message
	if err := json.Unmarshal(data, &response); err != nil {
		return auth, err
	}
	if response.Type != protocol.MsgTypeAuthResp {
		return auth, fmt.Errorf("unexpected control auth response")
	}
	encoded, _ := json.Marshal(response.Payload)
	_ = json.Unmarshal(encoded, &auth)
	return auth, nil
}

func (a *Agent) prepareControlSession(auth protocol.AuthRespPayload) (*planControlSession, error) {
	if auth.TrafficVersion < 1 {
		return nil, fmt.Errorf("Master requires reliable traffic protocol upgrade")
	}
	if err := protocol.ValidateRuleSyncStorage(protocol.RuleSyncPayload{TunnelPolicy: auth.TunnelPolicy, OutboundPolicy: auth.OutboundPolicy}); err != nil {
		return nil, err
	}
	plan, err := newPlanControlSession(auth, a.bootID)
	if err != nil {
		return nil, err
	}
	if err := a.traffic.bindOwner(auth, a.cfg.MasterURL); err != nil {
		return nil, err
	}
	if a.cfg.IsOutbound {
		if auth.TunnelPolicy == nil {
			return nil, fmt.Errorf("Master requires tunnel security upgrade")
		}
		a.security.Apply(*auth.TunnelPolicy)
		if auth.OutboundPolicy == nil {
			return nil, fmt.Errorf("Master does not support outbound policy synchronization")
		}
		a.applyOutboundPolicy(*auth.OutboundPolicy)
	}
	return plan, nil
}

func configureControlKeepalive(conn *websocket.Conn, seconds int) func() error {
	timeout := 30 * time.Second
	if seconds >= 20 {
		timeout = time.Duration(seconds) * time.Second
	}
	refresh := func() error { return conn.SetReadDeadline(time.Now().Add(timeout)) }
	_ = refresh()
	conn.SetPingHandler(func(data string) error {
		if err := conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second)); err != nil {
			return err
		}
		return refresh()
	})
	conn.SetPongHandler(func(string) error { return refresh() })
	return refresh
}

func (a *Agent) runControlReports(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.stopChan:
			return
		case <-ticker.C:
			if err := a.sendControlReports(conn); err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

func (a *Agent) sendControlReports(conn *websocket.Conn) error {
	metrics, snapshot := a.cachedObservations()
	if err := a.sendControl(conn, protocol.MsgTypeHeartbeat, protocol.HeartbeatPayload{
		Diagnostics: snapshot,
		Metrics:     metrics,
		Time:        time.Now().Unix(),
	}); err != nil {
		return err
	}
	if batch := a.traffic.pending(); batch != nil {
		if diagnostics.Enabled.Load() {
			a.traffic.observed.sendAttempts.Add(1)
		}
		return a.sendControl(conn, protocol.MsgTypeRuleReport, *batch)
	}
	return nil
}

func (a *Agent) sendControl(conn *websocket.Conn, kind protocol.MsgType, payload any) error {
	data, err := json.Marshal(protocol.Message{Type: kind, Payload: payload})
	if err != nil {
		return err
	}
	return a.writeTo(conn, websocket.TextMessage, data)
}

func (a *Agent) writeTo(conn *websocket.Conn, messageType int, data []byte) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.conn == nil || a.conn != conn {
		return net.ErrClosed
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteMessage(messageType, data)
}
