package compaction

import (
	"github.com/zeusbee/Hi-Agent/core"
	"strings"
	"testing"
)

func TestCompact(t *testing.T) {
	ms := []core.Message{{Role: "system", Content: "rules"}, {Role: "user", Content: strings.Repeat("x", 2000)}, {Role: "assistant", ToolCalls: []core.Call{{ID: "x", Type: "function", Function: core.Function{Name: "x", Arguments: "{}"}}}}, {Role: "tool", ToolCallID: "x", Content: "result"}, {Role: "assistant", Content: "answer"}, {Role: "user", Content: "new"}}
	got, err := Compact(ms, 1024)
	if err != nil || len(got) != 2 || got[0].Role != "system" || got[1].Content != "new" {
		t.Fatal(got, err)
	}
	if _, err = Compact([]core.Message{{Role: "user", Content: strings.Repeat("x", 2000)}}, 1024); err == nil {
		t.Fatal("budget ignored")
	}
}
