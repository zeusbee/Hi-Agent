package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/tools"
)

func (m *MCP) discover(startup context.Context, c MCPConfig, r *tools.Registry) error {
	var err error
	initialized, initErr := m.call(startup, "initialize", map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "go-agent-harness", "version": "1.0"}})
	if initErr != nil {
		m.Close()
		return initErr
	}
	var hello struct {
		Version      string `json:"protocolVersion"`
		Capabilities struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(initialized, &hello) != nil || hello.Version != "2024-11-05" || len(hello.Capabilities.Tools) == 0 {
		m.Close()
		return errors.New("MCP requires protocol 2024-11-05 and tools capability")
	}
	if err = m.notify("notifications/initialized"); err != nil {
		m.Close()
		return err
	}
	cursor := ""
	seen := map[string]bool{}
	for pages := 0; ; pages++ {
		if pages >= 100 {
			m.Close()
			return errors.New("MCP pagination limit")
		}
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := m.call(startup, "tools/list", params)
		if err != nil {
			m.Close()
			return err
		}
		var list struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Schema      json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
			Next string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			m.Close()
			return err
		}
		for _, t := range list.Tools {
			name := t.Name
			err = r.Register(tools.Tool{Definition: core.Definition{Name: c.Name + "__" + name, Description: t.Description, Parameters: t.Schema}, Run: func(ctx context.Context, args json.RawMessage) (string, error) {
				raw, err := m.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
				return string(raw), err
			}})
			if err != nil {
				m.Close()
				return err
			}
		}
		cursor = list.Next
		if cursor == "" {
			break
		}
		if seen[cursor] {
			m.Close()
			return errors.New("MCP cursor cycle")
		}
		seen[cursor] = true
	}
	return nil
}
