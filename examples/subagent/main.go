// 父任务委派独立历史的子任务，子任务使用普通 sum 工具。
package main

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/tools"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
	"os"
)

func main() {
	dir, err := os.MkdirTemp("", "demo-child-")
	d.Must(err)
	defer os.RemoveAll(dir)
	model := d.ModelFunc(func(ctx context.Context, ms []core.Message, specs []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		last := ms[len(ms)-1]
		if ms[0].Content == "父任务：委派计算" {
			if last.Role == "tool" {
				return d.Answer("父任务汇总：" + last.Content), core.Usage{}, nil
			}
			return core.Message{Role: "assistant", ToolCalls: []core.Call{d.Call("subagent", `{"task":"子任务：计算4+5"}`)}}, core.Usage{}, nil
		}
		return d.ToolModel("sum", `{"a":4,"b":5}`).Complete(ctx, ms, specs, emit)
	})
	r := tools.NewRegistry()
	d.Must(r.Register(d.SumTool()))
	e := d.Engine(model, r, dir, 1)
	ms, err := e.Run(context.Background(), "parent", "父任务：委派计算", nil)
	d.Must(err)
	d.Print(ms)
}
