package tools

import (
	"context"
	"encoding/json"
	"github.com/zeusbee/Hi-Agent/core"
)

func (r *Registry) Execute(ctx context.Context, c core.Call) (text string) {
	defer func() {
		if recover() != nil {
			text = `{"error":"tool panic"}`
		}
	}()
	r.mu.RLock()
	t, ok := r.tools[c.Function.Name]
	r.mu.RUnlock()
	if !ok {
		return `{"error":"unknown tool"}`
	}
	if !json.Valid([]byte(c.Function.Arguments)) {
		return `{"error":"invalid JSON arguments"}`
	}
	v, err := t.Run(ctx, json.RawMessage(c.Function.Arguments))
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(b)
	}
	if len(v) > 64<<10 {
		return v[:64<<10] + "\n[truncated]"
	}
	return v
}
