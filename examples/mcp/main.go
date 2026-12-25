// 默认启动本示例自身作为真实 stdio MCP 子进程，不依赖外部安装。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/zeusbee/Hi-Agent/mcp"
	"github.com/zeusbee/Hi-Agent/tools"

	d "github.com/zeusbee/Hi-Agent/internal/demo"
	"os"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--server" {
		serve()
		return
	}
	exe, err := os.Executable()
	d.Must(err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := tools.NewRegistry()
	m, err := mcp.StartMCP(ctx, mcp.MCPConfig{Name: "demo", Command: exe, Args: []string{"--server"}}, r)
	d.Must(err)
	defer m.Close()
	d.Print(r.Specs())
	fmt.Println(r.Execute(ctx, d.Call("demo__echo", `{"text":"你好 MCP"}`)))
}
func serve() {
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for scan.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Arguments struct {
					Text string `json:"text"`
				} `json:"arguments"`
			} `json:"params"`
		}
		d.Must(json.Unmarshal(scan.Bytes(), &req))
		if len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "mcp-demo", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "echo", "description": "返回输入文本", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]string{"type": "string"}}, "required": []string{"text"}}}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]string{"type": "text", "text": req.Params.Arguments.Text}}}
		default:
			d.Must(enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "unsupported"}}))
			continue
		}
		d.Must(enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}))
	}
	d.Must(scan.Err())
}
