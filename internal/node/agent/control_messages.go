package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"hyperrelay/pkg/protocol"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

func (a *Agent) readControlMessages(ctx context.Context, conn *websocket.Conn, plan *planControlSession, refresh func() error) error {
	var shell *nodeTerminal
	defer func() { shell.close() }()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		_ = refresh()

		var msg struct {
			Type    protocol.MsgType `json:"type"`
			Payload json.RawMessage  `json:"payload"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case protocol.MsgTypeTrafficAck:
			a.handleTrafficAck(msg.Payload)
		case protocol.MsgTypeRuleSync:
			if err := a.handleRuleSync(ctx, conn, plan, msg.Payload); err != nil {
				return err
			}
		case protocol.MsgTypeLookingGlassReq:
			var request protocol.LookingGlassReqPayload
			if json.Unmarshal(msg.Payload, &request) == nil {
				go a.replyLookingGlass(conn, request)
			}
		case protocol.MsgTypeTerminal:
			var frame protocol.TerminalFrame
			if json.Unmarshal(msg.Payload, &frame) == nil {
				shell = handleTerminal(ctx, shell, a.maintenance != nil && a.maintenance.Terminal, frame, func(frame protocol.TerminalFrame) error {
					return a.sendControl(conn, protocol.MsgTypeTerminal, frame)
				})
			}
		case protocol.MsgTypeNodeUpdate:
			var job protocol.NodeUpdateRequest
			if json.Unmarshal(msg.Payload, &job) == nil && len(job.ID) == 48 {
				a.startNodeUpdate(ctx, conn, job)
			}
		}
	}
}

func (a *Agent) handleTrafficAck(data json.RawMessage) {
	var ack protocol.TrafficAckPayload
	if err := json.Unmarshal(data, &ack); err != nil {
		return
	}
	j := a.journal()
	if j == nil {
		return
	}
	if err := j.acknowledge(ack); err != nil {
		logrus.Error("流量批次确认持久化失败，将保留重试状态")
	}
	if len(ack.Rejected) > 0 {
		logrus.Warnf("流量批次部分规则已删除或不属于本节点，拒绝计费规则 ID: %v", ack.Rejected)
	}
}

func (a *Agent) handleRuleSync(ctx context.Context, conn *websocket.Conn, plan *planControlSession, data json.RawMessage) error {
	var syncPayload protocol.RuleSyncPayload
	if err := json.Unmarshal(data, &syncPayload); err != nil {
		return nil
	}
	accepted, err := plan.admit(syncPayload)
	if err != nil {
		if syncPayload.Plan == nil {
			logrus.Warn("计划预检失败，保留先前有效计划")
			return nil
		}
		return a.sendControl(conn, protocol.MsgTypeRuleSyncAck, protocol.RuleSyncAckPayload{
			Version: syncPayload.Version,
			Plan:    protocol.Receipt(syncPayload, "rejected", err.Error()),
		})
	}
	if !accepted {
		return nil
	}
	if syncPayload.Plan != nil {
		ack := protocol.RuleSyncAckPayload{
			Version: syncPayload.Version,
			Plan:    protocol.Receipt(syncPayload, "prepared", ""),
		}
		if err := a.sendControl(conn, protocol.MsgTypeRuleSyncAck, ack); err != nil {
			return err
		}
	}

	if a.cfg.IsOutbound {
		if syncPayload.OutboundPolicy != nil {
			a.applyOutboundPolicy(*syncPayload.OutboundPolicy)
		}
		if syncPayload.TunnelPolicy != nil {
			a.security.Apply(*syncPayload.TunnelPolicy)
		}
	}
	logrus.Infof("收到主控规则同步指令，总计 %d 条规则", len(syncPayload.Rules))
	a.ruleControl.submit(ctx, conn, syncPayload)
	return nil
}

func (a *Agent) replyLookingGlass(conn *websocket.Conn, request protocol.LookingGlassReqPayload) {
	output, err := a.executeLookingGlass(request.Method, request.Target)
	response := protocol.LookingGlassRespPayload{ReqID: request.ReqID, Output: output}
	if err != nil && output == "" {
		response.Error = err.Error()
	}
	_ = a.sendControl(conn, protocol.MsgTypeLookingGlassResp, response)
}

func (a *Agent) executeLookingGlass(method, target string) (string, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()

	target = strings.TrimSpace(target)
	if method != "ping" || target == "" || strings.HasPrefix(target, "-") {
		return "", fmt.Errorf("invalid probe request")
	}
	protected, err := a.portMgr.protectedDestinationSet(ctx)
	if err != nil {
		return "", err
	}
	addresses, err := a.portMgr.destinationPolicy.ResolveProtected(ctx, target, 0, protected)
	if err != nil {
		return "", err
	}
	target = addresses[0].String()

	cmd := exec.CommandContext(ctx, "ping", "-c", "4", target)
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "ping", "-n", "4", target)
	}

	out, err := cmd.CombinedOutput()
	output := string(out)
	if err != nil && output == "" {
		output = fmt.Sprintf("Ping 失败: %v", err)
	}
	return output, err
}
