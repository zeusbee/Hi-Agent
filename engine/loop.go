package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/compaction"
	"github.com/zeusbee/Hi-Agent/core"
)

func (e *Engine) loop(ctx context.Context, history []core.Message, emit Sink) ([]core.Message, error) {
	for round := 0; round < e.Options.MaxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var err error
		history, err = compaction.Compact(history, e.Options.ContextBytes)
		if err != nil {
			return nil, err
		}
		specs := e.Tools.Specs()
		depth, _ := ctx.Value(depthKey{}).(int)
		if depth < e.Options.MaxDepth {
			specs = append(specs, core.ToolSpec{Type: "function", Function: core.Definition{Name: "subagent", Description: "委派独立子任务；子会话不继承父历史", Parameters: json.RawMessage(`{"type":"object","properties":{"task":{"type":"string"}},"required":["task"],"additionalProperties":false}`)}})
		}
		m, u, err := e.Model.Complete(ctx, history, specs, func(s string) error { return emit(core.Event{Type: "delta", Text: s}) })
		if err != nil {
			return nil, err
		}
		if m.Role != "assistant" {
			return nil, errors.New("model returned non-assistant role")
		}
		if len(m.ToolCalls) > 128 {
			return nil, errors.New("too many tool calls")
		}
		ids := map[string]bool{}
		for _, c := range m.ToolCalls {
			if c.ID == "" || ids[c.ID] || c.Type != "function" || !json.Valid([]byte(c.Function.Arguments)) {
				return nil, errors.New("invalid tool calls")
			}
			ids[c.ID] = true
		}
		history = append(history, m)
		if err = emit(core.Event{Type: "message", Messages: []core.Message{m}}); err != nil {
			return nil, err
		}
		if err = emit(core.Event{Type: "usage", Usage: &u}); err != nil {
			return nil, err
		}
		if len(m.ToolCalls) == 0 {
			return history, nil
		}
		results, err := e.executeTools(ctx, m.ToolCalls, depth)
		if err != nil {
			return nil, err
		}
		history = append(history, results...)
		if err := emit(core.Event{Type: "message", Messages: results}); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("maximum model rounds reached (%d)", e.Options.MaxRounds)
}
