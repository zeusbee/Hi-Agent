// 手动走完 assistant tool_calls → tool → assistant，不使用 agent loop。
package main

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/tools"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
)

func main() {
	ctx := context.Background()
	r := tools.NewRegistry()
	d.Must(r.Register(d.SumTool()))
	model := d.ToolModel("sum", `{"a":2,"b":3}`)
	history := []core.Message{d.User("计算2+3")}
	m, _, err := model.Complete(ctx, history, r.Specs(), nil)
	d.Must(err)
	d.Print(m)
	history = append(history, m)
	for _, c := range m.ToolCalls {
		history = append(history, core.Message{Role: "tool", ToolCallID: c.ID, Content: r.Execute(ctx, c)})
	}
	answer, _, err := model.Complete(ctx, history, r.Specs(), nil)
	d.Must(err)
	d.Print(answer)
}
