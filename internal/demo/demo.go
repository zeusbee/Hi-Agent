// Package demo supplies deterministic offline fixtures, not a real LLM.
// Example orchestration lives in each main, not in a shared dispatch function.
package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/engine"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"
	"log"
)

type ModelFunc func(context.Context, []core.Message, []core.ToolSpec, func(string) error) (core.Message, core.Usage, error)

func (f ModelFunc) Complete(c context.Context, m []core.Message, s []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
	return f(c, m, s, emit)
}
func Must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func Print(v any)                     { b, err := json.MarshalIndent(v, "", "  "); Must(err); fmt.Println(string(b)) }
func Answer(text string) core.Message { return core.Message{Role: "assistant", Content: text} }
func User(text string) core.Message   { return core.Message{Role: "user", Content: text} }
func Call(name, args string) core.Call {
	return core.Call{ID: "demo-call", Type: "function", Function: core.Function{Name: name, Arguments: args}}
}

// Echo reports the history size to make multi-turn state visible.
func Echo() core.Model {
	return ModelFunc(func(ctx context.Context, ms []core.Message, _ []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		if err := ctx.Err(); err != nil {
			return core.Message{}, core.Usage{}, err
		}
		text := fmt.Sprintf("离线模型：收到 %d 条历史，最后内容=%s", len(ms), ms[len(ms)-1].Content)
		if emit != nil {
			if err := emit(text); err != nil {
				return core.Message{}, core.Usage{}, err
			}
		}
		return Answer(text), core.Usage{}, nil
	})
}
func SumTool() tools.Tool {
	return tools.Tool{Definition: core.Definition{Name: "sum", Description: "两个整数相加", Parameters: json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"},"b":{"type":"integer"}},"required":["a","b"],"additionalProperties":false}`)}, Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var p struct {
			A *int `json:"a"`
			B *int `json:"b"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return "", err
		}
		if p.A == nil || p.B == nil {
			return "", fmt.Errorf("a and b required")
		}
		return fmt.Sprint(*p.A + *p.B), nil
	}}
}

// ToolModel asks for exactly one tool, then consumes its result.
func ToolModel(name, args string) core.Model {
	return ModelFunc(func(ctx context.Context, ms []core.Message, _ []core.ToolSpec, _ func(string) error) (core.Message, core.Usage, error) {
		if err := ctx.Err(); err != nil {
			return core.Message{}, core.Usage{}, err
		}
		last := ms[len(ms)-1]
		if last.Role == "tool" {
			return Answer("工具结果=" + last.Content), core.Usage{}, nil
		}
		return core.Message{Role: "assistant", ToolCalls: []core.Call{Call(name, args)}}, core.Usage{}, nil
	})
}
func Engine(model core.Model, r *tools.Registry, dir string, depth int) *engine.Engine {
	s, err := session.NewStore(dir)
	Must(err)
	o := engine.DefaultOptions()
	o.MaxDepth = depth
	e, err := engine.NewEngine(model, r, s, o)
	Must(err)
	return e
}
