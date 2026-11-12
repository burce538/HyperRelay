package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sync"

	"github.com/creack/pty"
	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

type WindowSize struct {
	Rows int `json:"Rows"`
	Cols int `json:"Cols"`
}

type PTYSession struct {
	cmd  *exec.Cmd
	ptmx *os.File
	inW  io.WriteCloser
	outR io.Reader
	mu   sync.Mutex
}

func StartPTYSession(rows, cols int) (*PTYSession, error) {
	if rows <= 0 {
		rows = 24
	}
	if cols <= 0 {
		cols = 80
	}

	shell := "/bin/bash"
	if runtime.GOOS == "windows" {
		shell = "cmd.exe"
	} else if _, err := os.Stat("/bin/bash"); err != nil {
		shell = "/bin/sh"
	}

	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	sess := &PTYSession{cmd: cmd}

	if runtime.GOOS != "windows" {
		ws := &pty.Winsize{
			Rows: uint16(rows),
			Cols: uint16(cols),
		}
		ptmx, err := pty.StartWithSize(cmd, ws)
		if err == nil {
			sess.ptmx = ptmx
			sess.inW = ptmx
			sess.outR = ptmx
			return sess, nil
		}
		logrus.Warnf("[Terminal] pty.StartWithSize 降级: %v", err)
	}

	// Windows 或不支持系统降级到 Pipes
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	sess.inW = stdinPipe
	sess.outR = stdoutPipe
	return sess, nil
}

func (s *PTYSession) WriteInput(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 首字节为 0x01 时为窗口缩放 JSON 控制指令
	if len(data) > 1 && data[0] == 1 {
		var ws WindowSize
		if err := json.Unmarshal(data[1:], &ws); err == nil && s.ptmx != nil {
			_ = pty.Setsize(s.ptmx, &pty.Winsize{
				Rows: uint16(ws.Rows),
				Cols: uint16(ws.Cols),
			})
			logrus.Debugf("[Terminal] 调整窗口大小: %d x %d", ws.Cols, ws.Rows)
		}
		return nil
	}

	_, err := s.inW.Write(data)
	return err
}

func (s *PTYSession) ReadOutput(buf []byte) (int, error) {
	return s.outR.Read(buf)
}

func (s *PTYSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ptmx != nil {
		_ = s.ptmx.Close()
	}
	if s.inW != nil {
		_ = s.inW.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	return nil
}

// Remote node terminals are not implemented yet. Never substitute a local
// Master shell for a requested node terminal, even for an administrator.
func HandleTerminalWS(c *gin.Context) {
	HandleCreateTerminalSession(c)
}

func HandleCreateTerminalSession(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{
		"code": 501,
		"msg":  "节点远程终端尚未实现，已禁用；不会启动主控本地终端",
	})
}
