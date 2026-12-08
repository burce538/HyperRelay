package terminal

import (
	"encoding/json"
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
)

type PTYSession struct {
	cmd   *exec.Cmd
	ptmx  *os.File
	close sync.Once
}

// StartPTYSession runs only on the agent host. Give the shell a minimal
// environment so process settings and service credentials are not inherited.
func StartPTYSession() (*PTYSession, error) {
	shell := "/bin/bash"
	args := []string{"--noprofile", "--norc", "-i"}
	if _, err := os.Stat(shell); err != nil {
		shell, args = "/bin/sh", []string{"-i"}
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = []string{"TERM=xterm-256color", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Env = append(cmd.Env, "HOME="+home)
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	return &PTYSession{cmd: cmd, ptmx: ptmx}, nil
}

func (s *PTYSession) WriteInput(data []byte) error {
	if len(data) > 1 && data[0] == 1 {
		var size struct{ Rows, Cols uint16 }
		if json.Unmarshal(data[1:], &size) == nil &&
			size.Rows >= 1 && size.Rows <= 250 && size.Cols >= 1 && size.Cols <= 500 {
			return pty.Setsize(s.ptmx, &pty.Winsize{Rows: size.Rows, Cols: size.Cols})
		}
		return nil
	}
	_, err := s.ptmx.Write(data)
	return err
}

func (s *PTYSession) ReadOutput(buf []byte) (int, error) { return s.ptmx.Read(buf) }

func (s *PTYSession) Close() {
	s.close.Do(func() {
		_ = s.ptmx.Close()
		_ = s.cmd.Process.Kill()
	})
}
