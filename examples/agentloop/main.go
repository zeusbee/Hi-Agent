// 复用完整有界循环，但不持久化本次历史。
package main

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/tools"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
	"os"
)

func main() {
	dir, err := os.MkdirTemp("", "demo-loop-")
	d.Must(err)
	defer os.RemoveAll(dir)
	r := tools.NewRegistry()
	d.Must(r.Register(d.SumTool()))
	e := d.Engine(d.ToolModel("sum", `{"a":10,"b":20}`), r, dir, 0)
	ms, err := e.RunHistory(context.Background(), []core.Message{d.User("计算10+20")}, func(ev core.Event) error { d.Print(ev); return nil })
	d.Must(err)
	d.Print(ms)
}
