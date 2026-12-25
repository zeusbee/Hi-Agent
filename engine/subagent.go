package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"strings"
)

func (e *Engine) subagent(ctx context.Context, c core.Call, depth int) string {
	fail := func(err error) string {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(b)
	}
	if depth >= e.Options.MaxDepth {
		return fail(errors.New("subagent depth limit"))
	}
	select {
	case e.children <- struct{}{}:
		defer func() { <-e.children }()
	default:
		return fail(errors.New("subagent concurrency limit"))
	}
	var p struct {
		Task string `json:"task"`
	}
	if err := json.Unmarshal([]byte(c.Function.Arguments), &p); err != nil {
		return fail(err)
	}
	if strings.TrimSpace(p.Task) == "" {
		return fail(errors.New("empty task"))
	}
	ms, err := e.loop(context.WithValue(ctx, depthKey{}, depth+1), []core.Message{{Role: "user", Content: p.Task}}, func(core.Event) error { return nil })
	if err != nil {
		return fail(err)
	}
	text := ms[len(ms)-1].Content
	if len(text) > 64<<10 {
		text = text[:64<<10]
	}
	return text
}
