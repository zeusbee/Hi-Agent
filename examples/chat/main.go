// 一次模型调用，不创建 Engine 或磁盘会话。
package main

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
)

func main() {
	m, _, err := d.Echo().Complete(context.Background(), []core.Message{d.User("你好")}, nil, nil)
	d.Must(err)
	d.Print(m)
}
