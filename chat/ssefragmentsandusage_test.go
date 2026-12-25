package chat

import (
	"strings"
	"testing"
)

func TestSSEFragmentsAndUsage(t *testing.T) {
	input := `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"read_","arguments":"{\"path\":"}},{"index":0,"id":"a","function":{"name":"other","arguments":"{}"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"name":"file","arguments":"\"x\"}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}

data: [DONE]

`
	m, u, err := parseSSE(strings.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}
	if u.Total != 7 || len(m.ToolCalls) != 2 || m.ToolCalls[0].ID != "a" || m.ToolCalls[1].Function.Name != "read_file" || m.ToolCalls[1].Function.Arguments != `{"path":"x"}` {
		t.Fatalf("%+v %+v", m, u)
	}
	for _, bad := range []string{strings.Replace(input, "data: [DONE]", "", 1), "data: {broken}\n\n", "data: {\"choices\":[{\"index\":0,\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n"} {
		if _, _, err := parseSSE(strings.NewReader(bad), nil); err == nil {
			t.Fatal("accepted broken SSE")
		}
	}
}
