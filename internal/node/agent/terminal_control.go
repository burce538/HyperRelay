package agent

import (
	"context"
	"time"

	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/terminal"
)

type nodeTerminal struct {
	id     string
	input  chan []byte
	ctx    context.Context
	cancel context.CancelFunc
}

func (s *nodeTerminal) close() {
	if s != nil {
		s.cancel()
	}
}

func handleTerminal(ctx context.Context, active *nodeTerminal, enabled bool, frame protocol.TerminalFrame, send func(protocol.TerminalFrame) error) *nodeTerminal {
	if len(frame.ID) != 48 || len(frame.Data) > protocol.MaxTerminalFrame {
		return active
	}
	if frame.Kind != "open" {
		if active != nil && active.id == frame.ID {
			switch frame.Kind {
			case "input":
				select {
				case active.input <- frame.Data:
				default:
					active.close()
				}
			case "close":
				active.close()
			}
		}
		return active
	}
	if !enabled || (active != nil && active.ctx.Err() == nil) {
		_ = send(protocol.TerminalFrame{ID: frame.ID, Kind: "error", Data: []byte("节点未启用远程终端或已有终端连接")})
		return active
	}
	pty, err := terminal.StartPTYSession()
	if err != nil {
		_ = send(protocol.TerminalFrame{ID: frame.ID, Kind: "error", Data: []byte("节点无法启动终端")})
		return active
	}
	sessionCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	session := &nodeTerminal{id: frame.ID, input: make(chan []byte, 16), ctx: sessionCtx, cancel: cancel}
	go func() {
		defer pty.Close()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case input := <-session.input:
				if pty.WriteInput(input) != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer session.close()
		buf := make([]byte, protocol.MaxTerminalFrame)
		for {
			n, err := pty.ReadOutput(buf)
			if n > 0 && send(protocol.TerminalFrame{ID: frame.ID, Kind: "data", Data: buf[:n]}) != nil {
				return
			}
			if err != nil {
				_ = send(protocol.TerminalFrame{ID: frame.ID, Kind: "closed"})
				return
			}
		}
	}()
	// Closing the PTY also unblocks an input write to a stalled shell.
	context.AfterFunc(sessionCtx, pty.Close)
	return session
}
