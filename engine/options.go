package engine

import (
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"
	"time"
)

type Options struct {
	MaxRounds        int
	Parallel         int
	ContextBytes     int
	MaxDepth         int
	SubagentParallel int
	ToolTimeout      time.Duration
}

func DefaultOptions() Options {
	return Options{MaxRounds: 8, Parallel: 4, ContextBytes: 64000, MaxDepth: 2, SubagentParallel: 2, ToolTimeout: 30 * time.Second}
}

type Engine struct {
	Model    core.Model
	Tools    *tools.Registry
	Store    *session.Store
	Options  Options
	children chan struct{}
}

func NewEngine(m core.Model, r *tools.Registry, s *session.Store, o Options) (*Engine, error) {
	if m == nil || r == nil || s == nil || o.MaxRounds < 1 || o.Parallel < 1 || o.ContextBytes < 1024 || o.MaxDepth < 0 || o.SubagentParallel < 1 || o.ToolTimeout <= 0 {
		return nil, errors.New("invalid engine options")
	}
	return &Engine{m, r, s, o, make(chan struct{}, o.SubagentParallel)}, nil
}

type depthKey struct{}
type Sink func(core.Event) error
