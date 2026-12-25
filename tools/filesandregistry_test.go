package tools

import (
	"context"
	"encoding/json"
	"github.com/zeusbee/Hi-Agent/core"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustRegister(t *testing.T, r *Registry, tool Tool) {
	t.Helper()
	if err := r.Register(tool); err != nil {
		t.Fatal(err)
	}
}
func spec(name string) core.Definition {
	return core.Definition{Name: name, Description: "test", Parameters: json.RawMessage(`{"type":"object"}`)}
}
func TestFilesAndRegistry(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry()
	root, err := Files(r, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, p := range []string{"../secret", "link/secret", "/etc/passwd", "."} {
		b, _ := json.Marshal(map[string]string{"path": p})
		got := r.Execute(context.Background(), core.Call{Function: core.Function{Name: "read_file", Arguments: string(b)}})
		if !strings.Contains(got, "error") {
			t.Fatalf("escape: %s %s", p, got)
		}
	}
	if got := r.Execute(context.Background(), core.Call{Function: core.Function{Name: "read_file", Arguments: `{"path":"ok"}`}}); got != "ok" {
		t.Fatal(got)
	}
	mustRegister(t, r, Tool{Definition: spec("panic"), Run: func(context.Context, json.RawMessage) (string, error) { panic("boom") }})
	if got := r.Execute(context.Background(), core.Call{Function: core.Function{Name: "panic", Arguments: "{}"}}); !strings.Contains(got, "panic") {
		t.Fatal(got)
	}
	if err := r.Register(Tool{Definition: spec("panic"), Run: func(context.Context, json.RawMessage) (string, error) { return "", nil }}); err == nil {
		t.Fatal("duplicate")
	}
}
