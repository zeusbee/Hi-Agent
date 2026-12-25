package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Wire shapes are shared by provider requests, session snapshots and the HTTP API.
func TestMessageAndEventWireRoundTrip(t *testing.T) {
	original := Event{Type: "commit", Messages: []Message{
		{Role: "assistant", ToolCalls: []Call{{ID: "call-1", Type: "function", Function: Function{Name: "read_file", Arguments: `{"path":"note"}`}}}},
		{Role: "tool", ToolCallID: "call-1", Content: "hello"},
	}, Usage: &Usage{Prompt: 2, Completion: 3, Total: 5}}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var got Event
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("wire shape changed: %s", data)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["messages"]; !ok {
		t.Fatal("missing messages")
	}
	if _, ok := wire["text"]; ok {
		t.Fatal("empty text must be omitted")
	}
}
