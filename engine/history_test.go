package engine

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
	"testing"
)

func TestRunHistoryDoesNotPersistOrMutate(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(_ context.Context, ms []core.Message, _ []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		return core.Message{Role: "assistant", Content: "answer"}, core.Usage{}, emit("answer")
	}))
	input := make([]core.Message, 1, 10)
	input[0] = core.Message{Role: "user", Content: "question"}
	got, err := e.RunHistory(context.Background(), input, nil)
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	if input[:2][1].Role != "" {
		t.Fatal("input backing array modified")
	}
	snapshot, err := e.Store.Snapshot("unused")
	if err != nil || len(snapshot) != 0 {
		t.Fatal(snapshot, err)
	}
}
