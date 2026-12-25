package mcp

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/tools"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMCPStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := tools.NewRegistry()
	m, err := StartMCP(ctx, MCPConfig{"test", exe, []string{"-test.run=^TestMCPHelper$", "--", "--mcp-helper"}}, r)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if len(r.Specs()) != 1 || r.Specs()[0].Function.Name != "test__echo" {
		t.Fatal(r.Specs())
	}
	text := r.Execute(ctx, core.Call{Function: core.Function{Name: "test__echo", Arguments: "{}"}})
	if !strings.Contains(text, "hello MCP") {
		t.Fatal(text)
	}
	if _, err := StartMCP(ctx, MCPConfig{"bad", "relative", nil}, tools.NewRegistry()); err == nil {
		t.Fatal("relative command accepted")
	}
}
