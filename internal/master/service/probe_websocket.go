package service

import (
	"net/http"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/gorilla/websocket"
)

func (m *NodeManager) acquireProbe(userID uint) bool {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()
	if m.probeCount >= 128 || m.probeUsers[userID] >= 4 {
		return false
	}
	if m.probeUsers == nil {
		m.probeUsers = make(map[uint]int)
	}
	m.probeCount++
	m.probeUsers[userID]++
	return true
}

func (m *NodeManager) releaseProbe(userID uint) {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()
	m.probeCount--
	m.probeUsers[userID]--
	if m.probeUsers[userID] == 0 {
		delete(m.probeUsers, userID)
	}
}

func (m *NodeManager) HandleStatusWebSocket(w http.ResponseWriter, r *http.Request, userID uint, session model.UserSession, pull bool) {
	if !m.acquireProbe(userID) {
		http.Error(w, "too many status connections", http.StatusTooManyRequests)
		return
	}
	defer m.releaseProbe(userID)
	conn, err := probeUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(64)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	requests := make(chan struct{}, 1)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			kind, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if pull && kind == websocket.TextMessage && string(message) == "pull" {
				select {
				case requests <- struct{}{}:
				default:
				}
			}
		}
	}()

	send := func() bool {
		var user model.User
		var current model.UserSession
		db := model.DB.WithContext(r.Context())
		if db.Select("id").Where("id = ? AND uid = ? AND token_expire > ?", session.ID, userID, time.Now().Unix()).Take(&current).Error != nil ||
			db.Select("id", "admin", "group_id", "banned").First(&user, userID).Error != nil || user.Banned {
			return false
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteJSON(m.GetStatusList(&user)) == nil
	}
	if !pull && !send() {
		return
	}
	refresh := time.NewTicker(2 * time.Second)
	defer refresh.Stop()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	expiry := time.NewTimer(time.Until(time.Unix(session.TokenExpire, 0)))
	defer expiry.Stop()
	for {
		select {
		case <-closed:
			return
		case <-expiry.C:
			return
		case <-heartbeat.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		case <-refresh.C:
			if pull {
				select {
				case <-requests:
				default:
					continue
				}
			}
			if !send() {
				return
			}
		}
	}
}
