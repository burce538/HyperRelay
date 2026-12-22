package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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
	if denied, err := a.ensureTrafficJournal(); err != nil {
		return err
	} else if denied {
		time.Sleep(5 * time.Second)
		return nil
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
	capabilities := protocol.PlanCapabilities()
	if runtime.GOOS == "linux" {
		capabilities = append(capabilities, protocol.UDPSourceBindCapability)
	}
	var trafficStream string
	if j := a.journal(); j != nil {
		trafficStream = j.stream()
	}
	tunnelPort := 0
	if a.cfg.IsOutbound && a.cfg.WSPort > 0 {
		tunnelPort = a.cfg.WSPort
	}
	payload := protocol.AuthPayload{
		Maintenance:         a.maintenance,
		PlanVersion:         protocol.PlanSchema,
		PlanCapabilities:    capabilities,
		SecurityVersion:     1,
		TargetPolicyVersion: 1,
		TunnelPublicKey:     a.identity.PublicKey(),
		Token:               a.cfg.Token,
		Version:             a.cfg.Version,
		IsOutbound:          a.cfg.IsOutbound,
		TunnelPort:          tunnelPort,
		PublicAddr:          a.cfg.PublicAddr,
		Hostname:            hostname,
		BootID:              a.bootID,
		PolicyVersion:       1,
		OutboundVersion:     1,
		OutboundStatus:      a.outboundSnapshot(),
		TrafficVersion:      2,
		TrafficStream:       trafficStream,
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
	j := a.journal()
	if j == nil {
		return nil, errors.New("traffic journal is not initialized")
	}
	if err := j.bindOwner(auth, a.cfg.MasterURL); err != nil {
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
	if j := a.journal(); j != nil {
		if batch := j.pending(); batch != nil {
			if diagnostics.Enabled.Load() {
				j.observed.sendAttempts.Add(1)
			}
			return a.sendControl(conn, protocol.MsgTypeRuleReport, *batch)
		}
	}
	return nil
}

var errDeviceGroupUnauthorized = errors.New("device group unauthorized")

func (a *Agent) ensureTrafficJournal() (bool, error) {
	if a.journal() != nil {
		return false, nil
	}
	groupID, connectHost, err := fetchDeviceGroupMeta(a.ctx, a.cfg.MasterURL, a.cfg.Token)
	if err != nil {
		if errors.Is(err, errDeviceGroupUnauthorized) {
			logrus.Errorf("鉴权失败: %v", err)
			return true, nil
		}
		return false, err
	}
	if a.cfg.IsOutbound && a.cfg.WSPort <= 0 {
		a.cfg.WSPort = resolveOutboundListenPort(connectHost)
	}
	dir, err := groupTrafficDirectory(a.cfg, groupID)
	if err != nil {
		return false, err
	}
	adoptLegacyGroupDirectory(filepath.Dir(dir), a.cfg.MasterURL, groupID, dir)
	j, err := openTrafficJournal(dir)
	if err != nil {
		return false, err
	}
	a.trafficMu.Lock()
	if a.traffic != nil || a.ctx.Err() != nil {
		a.trafficMu.Unlock()
		_ = j.close()
		return false, a.ctx.Err()
	}
	a.traffic = j
	a.trafficMu.Unlock()
	return false, nil
}

func resolveOutboundListenPort(connectHost string) int {
	if _, portStr, err := net.SplitHostPort(strings.TrimSpace(connectHost)); err == nil {
		if port, err := strconv.Atoi(portStr); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return 28888
}

func fetchDeviceGroupMeta(ctx context.Context, masterURL, token string) (uint, string, error) {
	endpoint := strings.TrimRight(masterURL, "/") + "/api/v1/client/config_v2?token=" + url.QueryEscape(token)
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("config_v2 status %d", resp.StatusCode)
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			DeviceGroup struct {
				ID          uint   `json:"id"`
				ConnectHost string `json:"connect_host"`
			} `json:"device_group"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, "", err
	}
	if parsed.Code != 0 || parsed.Data.DeviceGroup.ID == 0 {
		msg := strings.TrimSpace(parsed.Msg)
		if msg == "" {
			msg = "Token 无效或设备组不存在"
		}
		return 0, "", fmt.Errorf("%w: %s", errDeviceGroupUnauthorized, msg)
	}
	return parsed.Data.DeviceGroup.ID, parsed.Data.DeviceGroup.ConnectHost, nil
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
