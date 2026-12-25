// 复用完整有界循环，但不持久化本次历史。
package main

import (
	"context"
	"github.com/zeusbee/Hi-Agent/harness"
	d "github.com/zeusbee/Hi-Agent/internal/chapterdemo"
	"os"
)

func main() {
	dir, err := os.MkdirTemp("", "chapter-loop-")
	d.Must(err)
	defer os.RemoveAll(dir)
	r := harness.NewRegistry()
	d.Must(r.Register(d.SumTool()))
	e := d.Engine(d.ToolModel("sum", `{"a":10,"b":20}`), r, dir, 0)
	ms, err := e.RunHistory(context.Background(), []harness.Message{d.User("计算10+20")}, func(ev harness.Event) error { d.Print(ev); return nil })
	d.Must(err)
	d.Print(ms)
}
