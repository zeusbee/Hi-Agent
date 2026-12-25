package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type modelFunc func(context.Context, []core.Message, []core.ToolSpec, func(string) error) (core.Message, core.Usage, error)

func (f modelFunc) Complete(c context.Context, m []core.Message, t []core.ToolSpec, e func(string) error) (core.Message, core.Usage, error) {
	return f(c, m, t, e)
}
func newTestEngine(t *testing.T, m core.Model) *Engine {
	t.Helper()
	s, err := session.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(m, tools.NewRegistry(), s, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	return e
}
func mustRegister(t *testing.T, r *tools.Registry, tool tools.Tool) {
	t.Helper()
	if err := r.Register(tool); err != nil {
		t.Fatal(err)
	}
}
func spec(name string) core.Definition {
	return core.Definition{Name: name, Description: "test", Parameters: json.RawMessage(`{"type":"object"}`)}
}
func TestRunToolsHistoryRecovery(t *testing.T) {
	var step int
	var active, max atomic.Int32
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []core.Message, _ []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		step++
		if step == 1 {
			calls := []core.Call{}
			for i := 0; i < 6; i++ {
				calls = append(calls, core.Call{ID: fmt.Sprint(i), Type: "function", Function: core.Function{Name: "work", Arguments: "{}"}})
			}
			return core.Message{Role: "assistant", ToolCalls: calls}, core.Usage{}, nil
		}
		if step == 2 {
			if len(ms) != 8 {
				t.Errorf("messages=%d", len(ms))
			}
			for i := 0; i < 6; i++ {
				if ms[i+2].ToolCallID != fmt.Sprint(i) {
					t.Error("ordering")
				}
			}
		}
		if err := emit("ok"); err != nil {
			return core.Message{}, core.Usage{}, err
		}
		return core.Message{Role: "assistant", Content: "ok"}, core.Usage{Total: 1}, nil
	}))
	e.Options.Parallel = 2
	mustRegister(t, e.Tools, tools.Tool{Definition: spec("work"), Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := max.Load(); n > old; old = max.Load() {
			if max.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		return "done", nil
	}})
	ms, err := e.Run(context.Background(), "test", "hi", nil)
	if err != nil {
		t.Fatal(err)
	}
	if max.Load() > 2 || max.Load() < 2 {
		t.Fatalf("parallel=%d", max.Load())
	}
	if len(ms) != 9 {
		t.Fatal(len(ms))
	}
	ms, err = e.Run(context.Background(), "test", "again", nil)
	if err != nil || len(ms) != 11 {
		t.Fatalf("%d %v", len(ms), err)
	}
	if _, err = e.Store.Snapshot("../escape"); err == nil {
		t.Fatal("path escape")
	}
}

func TestRollbackCancelRoundsAndSink(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(ctx context.Context, _ []core.Message, _ []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		return core.Message{Role: "assistant", ToolCalls: []core.Call{{ID: "x", Type: "function", Function: core.Function{Name: "missing", Arguments: "{}"}}}}, core.Usage{}, nil
	}))
	e.Options.MaxRounds = 2
	if _, err := e.Run(context.Background(), "x", "hi", nil); err == nil {
		t.Fatal("no max rounds")
	}
	ms, err := e.Store.Snapshot("x")
	if err != nil || len(ms) != 0 {
		t.Fatal(ms, err)
	}
	e.Model = modelFunc(func(ctx context.Context, _ []core.Message, _ []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		return core.Message{}, core.Usage{}, emit("x")
	})
	if _, err := e.Run(context.Background(), "x", "hi", func(core.Event) error { return errors.New("disconnect") }); err == nil {
		t.Fatal("sink error ignored")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.Run(ctx, "x", "hi", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ms, err = e.Store.Snapshot("x")
	if err != nil || len(ms) != 0 {
		t.Fatal(ms, err)
	}
}

func TestSubagent(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []core.Message, specs []core.ToolSpec, _ func(string) error) (core.Message, core.Usage, error) {
		depth, _ := ctx.Value(depthKey{}).(int)
		if depth >= 1 {
			for _, s := range specs {
				if s.Function.Name == "subagent" {
					t.Error("depth tool exposed")
				}
			}
			return core.Message{Role: "assistant", Content: "child result"}, core.Usage{}, nil
		}
		if len(ms) == 1 {
			return core.Message{Role: "assistant", ToolCalls: []core.Call{{ID: "c", Type: "function", Function: core.Function{Name: "subagent", Arguments: `{"task":"child"}`}}}}, core.Usage{}, nil
		}
		if ms[2].Content != "child result" {
			t.Error(ms)
		}
		return core.Message{Role: "assistant", Content: "parent result"}, core.Usage{}, nil
	}))
	e.Options.MaxDepth = 1
	ms, err := e.Run(context.Background(), "parent", "task", nil)
	if err != nil || ms[len(ms)-1].Content != "parent result" {
		t.Fatal(ms, err)
	}
	e.children <- struct{}{}
	e.children <- struct{}{}
	if got := e.subagent(context.Background(), core.Call{Function: core.Function{Arguments: `{"task":"x"}`}}, 0); !strings.Contains(got, "concurrency") {
		t.Fatal(got)
	}
	<-e.children
	<-e.children
	if got := e.subagent(context.Background(), core.Call{}, 1); !strings.Contains(got, "depth") {
		t.Fatal(got)
	}
}

func TestInFlightCancellation(t *testing.T) {
	started := make(chan struct{})
	e := newTestEngine(t, modelFunc(func(ctx context.Context, _ []core.Message, _ []core.ToolSpec, _ func(string) error) (core.Message, core.Usage, error) {
		close(started)
		<-ctx.Done()
		return core.Message{}, core.Usage{}, ctx.Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := e.Run(ctx, "cancel", "hi", nil); done <- err }()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel stuck")
	}
	ms, err := e.Store.Snapshot("cancel")
	if err != nil || len(ms) != 0 {
		t.Fatal(ms, err)
	}
	unlock, err := e.Store.LockContext(context.Background(), "busy")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel2()
	if _, err = e.Run(ctx2, "busy", "hi", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestToolTimeout(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []core.Message, _ []core.ToolSpec, _ func(string) error) (core.Message, core.Usage, error) {
		if len(ms) == 1 {
			return core.Message{Role: "assistant", ToolCalls: []core.Call{{ID: "slow", Type: "function", Function: core.Function{Name: "slow", Arguments: "{}"}}}}, core.Usage{}, nil
		}
		if !strings.Contains(ms[2].Content, "deadline") {
			t.Error(ms[2])
		}
		return core.Message{Role: "assistant", Content: "handled"}, core.Usage{}, nil
	}))
	e.Options.ToolTimeout = 10 * time.Millisecond
	mustRegister(t, e.Tools, tools.Tool{Definition: spec("slow"), Run: func(ctx context.Context, _ json.RawMessage) (string, error) { <-ctx.Done(); return "", ctx.Err() }})
	if _, err := e.Run(context.Background(), "slow", "hi", nil); err != nil {
		t.Fatal(err)
	}
}
