package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func StartMCP(ctx context.Context, c MCPConfig, r *Registry) (*MCP, error) {
	if !strings.HasPrefix(c.Command, "/") || !validID.MatchString(c.Name) {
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
	initialized, initErr := m.call(startup, "initialize", map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "go-agent-harness", "version": "1.0"}})
	if initErr != nil {
		m.Close()
		return nil, initErr
	}
	var hello struct {
		Version      string `json:"protocolVersion"`
		Capabilities struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(initialized, &hello) != nil || hello.Version != "2024-11-05" || len(hello.Capabilities.Tools) == 0 {
		m.Close()
		return nil, errors.New("MCP requires protocol 2024-11-05 and tools capability")
	}
	if err = m.notify("notifications/initialized"); err != nil {
		m.Close()
		return nil, err
	}
	cursor := ""
	seen := map[string]bool{}
	for pages := 0; ; pages++ {
		if pages >= 100 {
			m.Close()
			return nil, errors.New("MCP pagination limit")
		}
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := m.call(startup, "tools/list", params)
		if err != nil {
			m.Close()
			return nil, err
		}
		var list struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Schema      json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
			Next string `json:"nextCursor"`
		}
		if err = json.Unmarshal(raw, &list); err != nil {
			m.Close()
			return nil, err
		}
		for _, t := range list.Tools {
			name := t.Name
			err = r.Register(Tool{Definition: Definition{c.Name + "__" + name, t.Description, t.Schema}, Run: func(ctx context.Context, args json.RawMessage) (string, error) {
				raw, err := m.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
				return string(raw), err
			}})
			if err != nil {
				m.Close()
				return nil, err
			}
		}
		cursor = list.Next
		if cursor == "" {
			break
		}
		if seen[cursor] {
			m.Close()
			return nil, errors.New("MCP cursor cycle")
		}
		seen[cursor] = true
	}
	return m, nil
}
func (m *MCP) notify(method string) error {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	_, err := m.stdin.Write(append(b, '\n'))
	return err
}
func (m *MCP) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("MCP closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.id++
	id := m.id
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	// Writes can block if the server stops reading; cancellation kills the transport.
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
			_ = m.cmd.Process.Kill()
		case <-done:
		}
	}()
	defer func() { close(done); <-exited }()
	if _, err = m.stdin.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			m.closed = true
			return nil, ctx.Err()
		case line, ok := <-m.lines:
			if !ok {
				m.closed = true
				return nil, io.EOF
			}
			if line.err != nil {
				m.closed = true
				return nil, line.err
			}
			var response struct {
				Version string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Method  string          `json:"method"`
				Result  json.RawMessage `json:"result"`
				Error   json.RawMessage `json:"error"`
			}
			if err = json.Unmarshal(line.data, &response); err != nil {
				return nil, err
			}
			if response.Version != "2.0" {
				return nil, errors.New("invalid JSON-RPC version")
			}
			if response.Method != "" {
				if len(response.ID) > 0 {
					reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": response.ID, "error": map[string]any{"code": -32601, "message": "client method unsupported"}})
					if _, err = m.stdin.Write(append(reply, '\n')); err != nil {
						return nil, err
					}
				}
				continue
			}
			var got int
			if json.Unmarshal(response.ID, &got) != nil || got != id {
				return nil, errors.New("MCP response ID mismatch")
			}
			if len(response.Error) > 0 {
				return nil, fmt.Errorf("MCP error: %s", response.Error)
			}
			if len(response.Result) == 0 {
				return nil, errors.New("missing MCP result")
			}
			return response.Result, nil
		}
	}
}
func (m *MCP) Close() error {
	m.once.Do(func() { _ = m.cmd.Process.Kill(); _ = m.stdin.Close(); <-m.wait })
	return nil
}
