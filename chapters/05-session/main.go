// 可重复运行：重建 Store/Engine 后恢复同一会话。
package main

import (
	"context"
	"flag"
	"github.com/zeusbee/Hi-Agent/harness"
	d "github.com/zeusbee/Hi-Agent/internal/chapterdemo"
)

func main() {
	dir := flag.String("sessions", ".sessions/chapter05", "会话目录")
	flag.Parse()
	e := d.Engine(d.Echo(), harness.NewRegistry(), *dir, 0)
	_, err := e.Run(context.Background(), "demo", "持久化问候", nil)
	d.Must(err)
	reopened, err := harness.NewStore(*dir)
	d.Must(err)
	ms, err := reopened.Snapshot("demo")
	d.Must(err)
	d.Print(ms)
}
