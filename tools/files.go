package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"io"
	"os"
)

// Files exposes read-only access through os.Root, including symlink traversal protection.
// core.Call Close after all requests finish; no arbitrary process/shell tool is registered.
func Files(r *Registry, dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	err = r.Register(Tool{Definition: core.Definition{Name: "read_file", Description: "读取工作目录内的普通文件，最多64KiB", Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)}, Run: func(ctx context.Context, args json.RawMessage) (string, error) {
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
