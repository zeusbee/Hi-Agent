// 可重复运行：重建 Store/Engine 后恢复同一会话。
package main

import (
	"context"
	"flag"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
)

func main() {
	dir := flag.String("sessions", ".sessions/session", "会话目录")
	flag.Parse()
	e := d.Engine(d.Echo(), tools.NewRegistry(), *dir, 0)
	_, err := e.Run(context.Background(), "demo", "持久化问候", nil)
	d.Must(err)
	reopened, err := session.NewStore(*dir)
	d.Must(err)
	ms, err := reopened.Snapshot("demo")
	d.Must(err)
	d.Print(ms)
}
