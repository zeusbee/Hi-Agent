package harness

import (
	"context"
	"testing"
)

func TestRunHistoryDoesNotPersistOrMutate(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(_ context.Context, ms []Message, _ []ToolSpec, emit func(string) error) (Message, Usage, error) {
		return Message{Role: "assistant", Content: "answer"}, Usage{}, emit("answer")
	}))
	input := make([]Message, 1, 10)
	input[0] = Message{Role: "user", Content: "question"}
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
