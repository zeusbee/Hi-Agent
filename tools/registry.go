package tools

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"sort"
	"sync"
)

type Tool struct {
	Definition core.Definition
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
func (r *Registry) Specs() []core.ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []core.ToolSpec{}
	for _, t := range r.tools {
		out = append(out, core.ToolSpec{Type: "function", Function: t.Definition})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Function.Name < out[j].Function.Name })
	return out
}
