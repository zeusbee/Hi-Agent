// 调用者显式维护内存历史，第二轮能看到第一轮。
package main

import (
	"context"
	"github.com/zeusbee/Hi-Agent/harness"
	d "github.com/zeusbee/Hi-Agent/internal/chapterdemo"
)

func main() {
	var history []harness.Message
	model := d.Echo()
	for _, input := range []string{"我叫小明", "你收到几条历史？"} {
		history = append(history, d.User(input))
		m, _, err := model.Complete(context.Background(), history, nil, nil)
		d.Must(err)
		history = append(history, m)
		d.Print(m)
	}
}
