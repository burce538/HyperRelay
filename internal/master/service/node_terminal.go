package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

const TerminalWebSocketProtocol = "hyperrelay-terminal"

var terminalUpgrader = websocket.Upgrader{
	Subprotocols: []string{TerminalWebSocketProtocol},
	CheckOrigin:  middleware.SameOrigin,
}

type terminalTicket struct {
	node     *ConnectedNode
	userID   uint
	loginID  uint
	expires  time.Time
	attached bool
	output   chan protocol.TerminalFrame
	ctx      context.Context
	cancel   context.CancelFunc
}

func (m *NodeManager) maintenanceNode(ctx context.Context, handle string) (*ConnectedNode, error) {
	if handle == "" || len(handle) > 256 {
		return nil, errors.New("请选择一个节点")
	}
	token, err := DefaultTelemetryService.ResolveNodeToken(ctx, handle)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	node := m.findNodeByKeyLocked(token)
	if node == nil || !node.Online || node.Conn == nil {
		return nil, errors.New("节点不在线")
	}
	return node, nil
}

func sendMaintenance(node *ConnectedNode, kind protocol.MsgType, data any) bool {
	payload, err := json.Marshal(protocol.Message{Type: kind, Payload: data})
	if err != nil {
		return false
	}
	select {
	case <-node.done:
		return false
	default:
	}
	select {
	case node.SendChan <- payload:
		return true
	default:
		return false
	}
}

func (m *NodeManager) CreateTerminal(ctx context.Context, handle string, userID, loginID uint) (string, error) {
	node, err := m.maintenanceNode(ctx, handle)
	if err != nil {
		return "", err
	}
	if !node.Maintenance.Terminal {
		return "", errors.New("节点未启用 HTTPS 远程终端")
	}
	m.maintenanceMu.Lock()
	defer m.maintenanceMu.Unlock()
	now := time.Now()
	for id, entry := range m.terminals {
		if !entry.attached && !entry.expires.After(now) {
			entry.cancel()
			delete(m.terminals, id)
		}
	}
	nodeKey := node.InstanceKey()
	for _, entry := range m.terminals {
		if entry.node == node || entry.node.InstanceKey() == nodeKey {
			return "", errors.New("该节点已有终端会话")
		}
	}
	if len(m.terminals) >= 16 {
		return "", errors.New("终端会话已达上限")
	}
	if m.terminals == nil {
		m.terminals = make(map[string]*terminalTicket)
	}
	id := middleware.GenerateToken()
	lifetime, cancel := context.WithCancel(context.Background())
	m.terminals[id] = &terminalTicket{
		node: node, userID: userID, loginID: loginID, expires: now.Add(30 * time.Second),
		output: make(chan protocol.TerminalFrame, 32), ctx: lifetime, cancel: cancel,
	}
	return id, nil
}

func (m *NodeManager) acceptTerminalFrame(node *ConnectedNode, frame protocol.TerminalFrame) {
	if len(frame.Data) > protocol.MaxTerminalFrame || (frame.Kind != "data" && frame.Kind != "error" && frame.Kind != "closed") {
		return
	}
	m.maintenanceMu.Lock()
	defer m.maintenanceMu.Unlock()
	entry := m.terminals[frame.ID]
	if entry == nil || !entry.attached || entry.node != node {
		return
	}
	select {
	case entry.output <- frame:
	default:
		entry.cancel()
	}
}

func (m *NodeManager) ServeTerminal(w http.ResponseWriter, r *http.Request, id string, userID uint, session model.UserSession) {
	if !middleware.SameOrigin(r) || !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "invalid terminal origin or upgrade", http.StatusForbidden)
		return
	}
	m.maintenanceMu.Lock()
	entry := m.terminals[id]
	if entry == nil || entry.userID != userID || entry.loginID != session.ID || entry.attached || !entry.expires.After(time.Now()) {
		m.maintenanceMu.Unlock()
		http.Error(w, "invalid terminal session", http.StatusNotFound)
		return
	}
	entry.attached = true
	m.maintenanceMu.Unlock()
	defer func() {
		entry.cancel()
		m.maintenanceMu.Lock()
		delete(m.terminals, id)
		m.maintenanceMu.Unlock()
	}()

	ws, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	send := func(kind string, data []byte) bool {
		return sendMaintenance(entry.node, protocol.MsgTypeTerminal, protocol.TerminalFrame{ID: id, Kind: kind, Data: data})
	}
	if !send("open", nil) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1013, "节点控制通道不可用"), time.Now().Add(time.Second))
		return
	}
	defer send("close", nil)
	logrus.WithFields(logrus.Fields{"admin_id": userID, "node_id": entry.node.ID}).Info("节点终端会话开始")
	defer logrus.WithFields(logrus.Fields{"admin_id": userID, "node_id": entry.node.ID}).Info("节点终端会话结束")
	ws.SetReadLimit(protocol.MaxTerminalFrame)
	_ = ws.SetReadDeadline(time.Now().Add(45 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	go func() {
		defer entry.cancel()
		for {
			kind, frame, err := ws.ReadMessage()
			if err != nil || (kind != websocket.BinaryMessage && kind != websocket.TextMessage) ||
				len(frame) > protocol.MaxTerminalFrame || !send("input", frame) {
				return
			}
		}
	}()
	authCheck := time.NewTicker(5 * time.Second)
	ping := time.NewTicker(15 * time.Second)
	expiry := time.NewTimer(30 * time.Minute)
	defer authCheck.Stop()
	defer ping.Stop()
	defer expiry.Stop()
	for {
		select {
		case <-entry.ctx.Done():
			return
		case <-entry.node.done:
			return
		case <-expiry.C:
			return
		case <-authCheck.C:
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			valid := terminalAdminSession(ctx, userID, session.ID)
			cancel()
			if !valid {
				return
			}
		case <-ping.C:
			if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		case frame := <-entry.output:
			_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if frame.Kind == "error" {
				_ = ws.WriteMessage(websocket.TextMessage, frame.Data)
				return
			}
			if frame.Kind == "closed" || ws.WriteMessage(websocket.BinaryMessage, frame.Data) != nil {
				return
			}
		}
	}
}

func terminalAdminSession(ctx context.Context, userID, loginID uint) bool {
	var login model.UserSession
	var user model.User
	db := model.DB.WithContext(ctx)
	return db.Select("id").Where("id = ? AND uid = ? AND token_expire > ?", loginID, userID, time.Now().Unix()).Take(&login).Error == nil &&
		db.Select("id", "admin", "banned").First(&user, userID).Error == nil && user.Admin && !user.Banned
}
