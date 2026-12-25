package engine

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
	"sync"
)

func (e *Engine) executeTools(ctx context.Context, calls []core.Call, depth int) ([]core.Message, error) {
	results := make([]core.Message, len(calls))
	sem := make(chan struct{}, e.Options.Parallel)
	var wg sync.WaitGroup
	for i, c := range calls {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		}
		wg.Add(1)
		go func(i int, c core.Call) {
			defer wg.Done()
			defer func() { <-sem }()
			tc, cancel := context.WithTimeout(ctx, e.Options.ToolTimeout)
			defer cancel()
			var text string
			if c.Function.Name == "subagent" {
				text = e.subagent(tc, c, depth)
			} else {
				text = e.Tools.Execute(tc, c)
			}
			results[i] = core.Message{Role: "tool", Content: text, ToolCallID: c.ID}
		}(i, c)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return results, nil
}
