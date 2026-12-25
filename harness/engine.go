package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	Model    Model
	Tools    *Registry
	Store    *Store
	Options  Options
	children chan struct{}
}

func NewEngine(m Model, r *Registry, s *Store, o Options) (*Engine, error) {
	if m == nil || r == nil || s == nil || o.MaxRounds < 1 || o.Parallel < 1 || o.ContextBytes < 1024 || o.MaxDepth < 0 || o.SubagentParallel < 1 || o.ToolTimeout <= 0 {
		return nil, errors.New("invalid engine options")
	}
	return &Engine{m, r, s, o, make(chan struct{}, o.SubagentParallel)}, nil
}

type depthKey struct{}
type Sink func(Event) error

func (e *Engine) Run(ctx context.Context, id, input string, sink Sink) ([]Message, error) {
	if strings.TrimSpace(input) == "" {
		return nil, errors.New("empty input")
	}
	unlock, err := e.Store.lockContext(ctx, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	history, err := e.Store.recover(id)
	if err != nil {
		return nil, err
	}
	if err = e.Store.append(id, Event{Type: "begin"}); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = e.Store.recover(id)
		}
	}()
	emit := func(ev Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.Store.append(id, ev); err != nil {
			return err
		}
		if sink != nil {
			return sink(ev)
		}
		return nil
	}
	history = append(history, Message{Role: "user", Content: input})
	result, err := e.loop(ctx, history, emit)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = e.Store.append(id, Event{Type: "commit", Messages: result}); err != nil {
		return nil, err
	}
	committed = true
	return result, nil
}

// compact drops whole old user turns, never separating tool calls from results.
// This is deterministic lossy compaction, not model-generated summarization.
func compact(ms []Message, budget int) ([]Message, error) {
	size := func(m []Message) int { b, _ := json.Marshal(m); return len(b) }
	for size(ms) > budget {
		first := -1
		next := -1
		for i, m := range ms {
			if m.Role == "user" {
				if first < 0 {
					first = i
				} else {
					next = i
					break
				}
			}
		}
		if next < 0 {
			return nil, errors.New("latest turn exceeds context byte budget")
		}
		prefix := append([]Message(nil), ms[:first]...)
		ms = append(prefix, ms[next:]...)
	}
	return ms, nil
}
func (e *Engine) loop(ctx context.Context, history []Message, emit Sink) ([]Message, error) {
	for round := 0; round < e.Options.MaxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var err error
		history, err = compact(history, e.Options.ContextBytes)
		if err != nil {
			return nil, err
		}
		specs := e.Tools.Specs()
		depth, _ := ctx.Value(depthKey{}).(int)
		if depth < e.Options.MaxDepth {
			specs = append(specs, ToolSpec{"function", Definition{"subagent", "委派独立子任务；子会话不继承父历史", json.RawMessage(`{"type":"object","properties":{"task":{"type":"string"}},"required":["task"],"additionalProperties":false}`)}})
		}
		m, u, err := e.Model.Complete(ctx, history, specs, func(s string) error { return emit(Event{Type: "delta", Text: s}) })
		if err != nil {
			return nil, err
		}
		if m.Role != "assistant" {
			return nil, errors.New("model returned non-assistant role")
		}
		if len(m.ToolCalls) > 128 {
			return nil, errors.New("too many tool calls")
		}
		ids := map[string]bool{}
		for _, c := range m.ToolCalls {
			if c.ID == "" || ids[c.ID] || c.Type != "function" || !json.Valid([]byte(c.Function.Arguments)) {
				return nil, errors.New("invalid tool calls")
			}
			ids[c.ID] = true
		}
		history = append(history, m)
		if err = emit(Event{Type: "message", Messages: []Message{m}}); err != nil {
			return nil, err
		}
		if err = emit(Event{Type: "usage", Usage: &u}); err != nil {
			return nil, err
		}
		if len(m.ToolCalls) == 0 {
			return history, nil
		}
		results := make([]Message, len(m.ToolCalls))
		sem := make(chan struct{}, e.Options.Parallel)
		var wg sync.WaitGroup
		for i, c := range m.ToolCalls {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				wg.Wait()
				return nil, ctx.Err()
			}
			wg.Add(1)
			go func(i int, c Call) {
				defer wg.Done()
				defer func() { <-sem }()
				tc, cancel := context.WithTimeout(ctx, e.Options.ToolTimeout)
				defer cancel()
				var text string
				if c.Function.Name == "subagent" {
					text = e.subagent(tc, c, depth)
				} else {
					text = e.Tools.execute(tc, c)
				}
				results[i] = Message{Role: "tool", Content: text, ToolCallID: c.ID}
			}(i, c)
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		history = append(history, results...)
		if err := emit(Event{Type: "message", Messages: results}); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("maximum model rounds reached (%d)", e.Options.MaxRounds)
}
func (e *Engine) subagent(ctx context.Context, c Call, depth int) string {
	fail := func(err error) string {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(b)
	}
	if depth >= e.Options.MaxDepth {
		return fail(errors.New("subagent depth limit"))
	}
	select {
	case e.children <- struct{}{}:
		defer func() { <-e.children }()
	default:
		return fail(errors.New("subagent concurrency limit"))
	}
	var p struct {
		Task string `json:"task"`
	}
	if err := json.Unmarshal([]byte(c.Function.Arguments), &p); err != nil {
		return fail(err)
	}
	if strings.TrimSpace(p.Task) == "" {
		return fail(errors.New("empty task"))
	}
	ms, err := e.loop(context.WithValue(ctx, depthKey{}, depth+1), []Message{{Role: "user", Content: p.Task}}, func(Event) error { return nil })
	if err != nil {
		return fail(err)
	}
	text := ms[len(ms)-1].Content
	if len(text) > 64<<10 {
		text = text[:64<<10]
	}
	return text
}
