// 真正通过本机 HTTP 运行 JSON/SSE 请求，演示结束自动退出。
package main

import (
	"fmt"
	"github.com/zeusbee/Hi-Agent/harness"
	d "github.com/zeusbee/Hi-Agent/internal/chapterdemo"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
)

func main() {
	dir, err := os.MkdirTemp("", "chapter-http-")
	d.Must(err)
	defer os.RemoveAll(dir)
	e := d.Engine(d.Echo(), harness.NewRegistry(), dir, 0)
	srv := httptest.NewServer(harness.Handler(e, "demo-token"))
	defer srv.Close()
	for _, stream := range []bool{false, true} {
		req, err := http.NewRequest("POST", srv.URL+"/v1/sessions/demo/runs", strings.NewReader(fmt.Sprintf(`{"input":"协议演示","stream":%t}`, stream)))
		d.Must(err)
		req.Header.Set("Authorization", "Bearer demo-token")
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		d.Must(err)
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		d.Must(err)
		fmt.Println(resp.Status, resp.Header.Get("Content-Type"))
		fmt.Print(string(b))
		if resp.StatusCode != 200 {
			panic("unexpected status")
		}
	}
}
