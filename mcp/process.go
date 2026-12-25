package mcp

import (
	"bufio"
	"context"
	"errors"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// MCPConfig is administrator-only configuration, never accepted from model arguments.
// Command must be an absolute executable path. Args are passed directly, without a shell.
type MCPConfig struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}
type rpcLine struct {
	data []byte
	err  error
}
type MCP struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan rpcLine
	id     int
	closed bool
	once   sync.Once
	wait   chan error
}

func StartMCP(ctx context.Context, c MCPConfig, r *tools.Registry) (*MCP, error) {
	if !strings.HasPrefix(c.Command, "/") || !session.ValidID(c.Name) {
		return nil, errors.New("MCP needs absolute command and valid name")
	}
	cmd := exec.CommandContext(ctx, c.Command, c.Args...)
	cmd.WaitDelay = 0 // Close kills the direct child; process trees require external sandboxing.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// Do not inherit API keys or other host environment variables.
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	m := &MCP{cmd: cmd, stdin: stdin, lines: make(chan rpcLine, 8), wait: make(chan error, 1)}
	readCtx, cancel := context.WithCancel(ctx)
	go func() {
		defer cancel()
		defer close(m.lines)
		s := bufio.NewScanner(stdout)
		s.Buffer(make([]byte, 4096), 2<<20)
		for s.Scan() {
			b := append([]byte(nil), s.Bytes()...)
			select {
			case m.lines <- rpcLine{data: b}:
			case <-readCtx.Done():
				return
			}
		}
		err := s.Err()
		if err == nil {
			err = io.EOF
		}
		select {
		case m.lines <- rpcLine{err: err}:
		case <-readCtx.Done():
		}
	}()
	go func() { m.wait <- cmd.Wait(); cancel() }()
	startup, startupCancel := context.WithTimeout(ctx, 15*time.Second)
	defer startupCancel()
	// Bound even a blocked notification write during startup.
	startupDone := make(chan struct{})
	startupExited := make(chan struct{})
	go func() {
		defer close(startupExited)
		select {
		case <-startup.Done():
			_ = cmd.Process.Kill()
		case <-startupDone:
		}
	}()
	defer func() { close(startupDone); <-startupExited }()
	if err := m.discover(startup, c, r); err != nil {
		return nil, err
	}
	return m, nil
}
func (m *MCP) Close() error {
	m.once.Do(func() { _ = m.cmd.Process.Kill(); _ = m.stdin.Close(); <-m.wait })
	return nil
}
