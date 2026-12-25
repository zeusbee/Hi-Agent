// Package chapterdemo supplies deterministic offline fixtures, not a real LLM.
// Chapter orchestration lives in each main, not in a shared dispatch function.
package chapterdemo

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/zeusbee/Hi-Agent/harness"
)

type ModelFunc func(context.Context, []harness.Message, []harness.ToolSpec, func(string) error) (harness.Message, harness.Usage, error)

func (f ModelFunc) Complete(c context.Context, m []harness.Message, s []harness.ToolSpec, emit func(string) error) (harness.Message, harness.Usage, error) {
	return f(c, m, s, emit)
}
func Must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func Print(v any)                        { b, err := json.MarshalIndent(v, "", "  "); Must(err); fmt.Println(string(b)) }
func Answer(text string) harness.Message { return harness.Message{Role: "assistant", Content: text} }
func User(text string) harness.Message   { return harness.Message{Role: "user", Content: text} }
func Call(name, args string) harness.Call {
	return harness.Call{ID: "demo-call", Type: "function", Function: harness.Function{Name: name, Arguments: args}}
}

// Echo reports the history size to make multi-turn state visible.
func Echo() harness.Model {
	return ModelFunc(func(ctx context.Context, ms []harness.Message, _ []harness.ToolSpec, emit func(string) error) (harness.Message, harness.Usage, error) {
		if err := ctx.Err(); err != nil {
			return harness.Message{}, harness.Usage{}, err
		}
		text := fmt.Sprintf("离线模型：收到 %d 条历史，最后内容=%s", len(ms), ms[len(ms)-1].Content)
		if emit != nil {
			if err := emit(text); err != nil {
				return harness.Message{}, harness.Usage{}, err
			}
		}
		return Answer(text), harness.Usage{}, nil
	})
}
func SumTool() harness.Tool {
	return harness.Tool{Definition: harness.Definition{Name: "sum", Description: "两个整数相加", Parameters: json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"},"b":{"type":"integer"}},"required":["a","b"],"additionalProperties":false}`)}, Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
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
func ToolModel(name, args string) harness.Model {
	return ModelFunc(func(ctx context.Context, ms []harness.Message, _ []harness.ToolSpec, _ func(string) error) (harness.Message, harness.Usage, error) {
		if err := ctx.Err(); err != nil {
			return harness.Message{}, harness.Usage{}, err
		}
		last := ms[len(ms)-1]
		if last.Role == "tool" {
			return Answer("工具结果=" + last.Content), harness.Usage{}, nil
		}
		return harness.Message{Role: "assistant", ToolCalls: []harness.Call{Call(name, args)}}, harness.Usage{}, nil
	})
}
func Engine(model harness.Model, r *harness.Registry, dir string, depth int) *harness.Engine {
	s, err := harness.NewStore(dir)
	Must(err)
	o := harness.DefaultOptions()
	o.MaxDepth = depth
	e, err := harness.NewEngine(model, r, s, o)
	Must(err)
	return e
}
