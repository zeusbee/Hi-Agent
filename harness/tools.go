package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

type Tool struct {
	Definition Definition
	Run        func(context.Context, json.RawMessage) (string, error)
}
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }
func (r *Registry) Register(t Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t.Definition.Name == "" || t.Definition.Name == "subagent" || t.Run == nil || !json.Valid(t.Definition.Parameters) {
		return errors.New("invalid tool")
	}
	if _, ok := r.tools[t.Definition.Name]; ok {
		return errors.New("duplicate tool")
	}
	r.tools[t.Definition.Name] = t
	return nil
}
func (r *Registry) Specs() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []ToolSpec{}
	for _, t := range r.tools {
		out = append(out, ToolSpec{"function", t.Definition})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Function.Name < out[j].Function.Name })
	return out
}
func (r *Registry) execute(ctx context.Context, c Call) (text string) {
	defer func() {
		if recover() != nil {
			text = `{"error":"tool panic"}`
		}
	}()
	r.mu.RLock()
	t, ok := r.tools[c.Function.Name]
	r.mu.RUnlock()
	if !ok {
		return `{"error":"unknown tool"}`
	}
	if !json.Valid([]byte(c.Function.Arguments)) {
		return `{"error":"invalid JSON arguments"}`
	}
	v, err := t.Run(ctx, json.RawMessage(c.Function.Arguments))
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(b)
	}
	if len(v) > 64<<10 {
		return v[:64<<10] + "\n[truncated]"
	}
	return v
}

// Files exposes read-only access through os.Root, including symlink traversal protection.
// Call Close after all requests finish; no arbitrary process/shell tool is registered.
func Files(r *Registry, dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	err = r.Register(Tool{Definition: Definition{"read_file", "读取工作目录内的普通文件，最多64KiB", json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)}, Run: func(ctx context.Context, args json.RawMessage) (string, error) {
		var p struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		info, err := root.Stat(p.Path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("not a regular file")
		}
		f, err := root.Open(p.Path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err = f.Stat()
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("not a regular file")
		}
		b, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
		if len(b) > 64<<10 {
			return "", fmt.Errorf("file exceeds 64KiB")
		}
		return string(b), err
	}})
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}
