package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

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
