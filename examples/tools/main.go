// 工具系统独立使用：注册、规格、重复检测、正常/错误调用。
package main

import (
	"context"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/tools"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
)

func main() {
	r := tools.NewRegistry()
	d.Must(r.Register(d.SumTool()))
	d.Print(r.Specs())
	fmt.Println("重复注册:", r.Register(d.SumTool()))
	for _, c := range []core.Call{d.Call("sum", `{"a":7,"b":8}`), d.Call("sum", `{"a":7}`), d.Call("missing", `{}`)} {
		fmt.Println(r.Execute(context.Background(), c))
	}
}
