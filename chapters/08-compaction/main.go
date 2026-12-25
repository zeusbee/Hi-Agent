// 展示整回合裁剪与最新回合超预算错误，不调用模型。
package main

import (
	"fmt"
	"github.com/zeusbee/Hi-Agent/contextwindow"
	"github.com/zeusbee/Hi-Agent/harness"
	d "github.com/zeusbee/Hi-Agent/internal/chapterdemo"
	"strings"
)

func main() {
	history := []harness.Message{{Role: "system", Content: "规则"}, d.User(strings.Repeat("旧", 1000)), {Role: "assistant", ToolCalls: []harness.Call{d.Call("sum", `{"a":1,"b":2}`)}}, {Role: "tool", ToolCallID: "demo-call", Content: "3"}, d.Answer("3"), d.User("新问题")}
	role := func(m harness.Message) string { return m.Role }
	ms, err := contextwindow.Compact(history, 1024, role)
	d.Must(err)
	fmt.Printf("压缩前%d条，压缩后%d条\n", len(history), len(ms))
	d.Print(ms)
	_, err = contextwindow.Compact([]harness.Message{d.User(strings.Repeat("x", 2048))}, 1024, role)
	fmt.Println("最新回合超预算:", err)
}
