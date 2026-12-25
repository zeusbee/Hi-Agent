package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type modelFunc func(context.Context, []Message, []ToolSpec, func(string) error) (Message, Usage, error)

func (f modelFunc) Complete(c context.Context, m []Message, t []ToolSpec, e func(string) error) (Message, Usage, error) {
	return f(c, m, t, e)
}
func newTestEngine(t *testing.T, m Model) *Engine {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(m, NewRegistry(), s, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	return e
}
func mustRegister(t *testing.T, r *Registry, tool Tool) {
	t.Helper()
	if err := r.Register(tool); err != nil {
		t.Fatal(err)
	}
}
func spec(name string) Definition {
	return Definition{name, "test", json.RawMessage(`{"type":"object"}`)}
}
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
func TestOpenAIHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("bad request")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	o := &OpenAI{BaseURL: srv.URL + "/v1", APIKey: "secret", Model: "test"}
	var text string
	m, _, err := o.Complete(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, func(s string) error { text += s; return nil })
	if err != nil || m.Content != "hello" || text != "hello" {
		t.Fatalf("%+v %v", m, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = o.Complete(ctx, nil, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestRunToolsHistoryRecovery(t *testing.T) {
	var step int
	var active, max atomic.Int32
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []Message, _ []ToolSpec, emit func(string) error) (Message, Usage, error) {
		step++
		if step == 1 {
			calls := []Call{}
			for i := 0; i < 6; i++ {
				calls = append(calls, Call{fmt.Sprint(i), "function", Function{"work", "{}"}})
			}
			return Message{Role: "assistant", ToolCalls: calls}, Usage{}, nil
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
			return Message{}, Usage{}, err
		}
		return Message{Role: "assistant", Content: "ok"}, Usage{Total: 1}, nil
	}))
	e.Options.Parallel = 2
	mustRegister(t, e.Tools, Tool{spec("work"), func(ctx context.Context, _ json.RawMessage) (string, error) {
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
	if err = e.Store.append("test", Event{Type: "begin"}); err != nil {
		t.Fatal(err)
	}
	if err = e.Store.append("test", Event{Type: "delta", Text: "uncommitted"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(e.Store.path("test"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":`)
	f.Close()
	snapshot, err := e.Store.Snapshot("test")
	if err != nil || len(snapshot) != 9 {
		t.Fatalf("%d %v", len(snapshot), err)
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
	e := newTestEngine(t, modelFunc(func(ctx context.Context, _ []Message, _ []ToolSpec, emit func(string) error) (Message, Usage, error) {
		return Message{Role: "assistant", ToolCalls: []Call{{"x", "function", Function{"missing", "{}"}}}}, Usage{}, nil
	}))
	e.Options.MaxRounds = 2
	if _, err := e.Run(context.Background(), "x", "hi", nil); err == nil {
		t.Fatal("no max rounds")
	}
	ms, err := e.Store.Snapshot("x")
	if err != nil || len(ms) != 0 {
		t.Fatal(ms, err)
	}
	e.Model = modelFunc(func(ctx context.Context, _ []Message, _ []ToolSpec, emit func(string) error) (Message, Usage, error) {
		return Message{}, Usage{}, emit("x")
	})
	if _, err := e.Run(context.Background(), "x", "hi", func(Event) error { return errors.New("disconnect") }); err == nil {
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
func TestFilesAndRegistry(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry()
	root, err := Files(r, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, p := range []string{"../secret", "link/secret", "/etc/passwd", "."} {
		b, _ := json.Marshal(map[string]string{"path": p})
		got := r.execute(context.Background(), Call{Function: Function{"read_file", string(b)}})
		if !strings.Contains(got, "error") {
			t.Fatalf("escape: %s %s", p, got)
		}
	}
	if got := r.execute(context.Background(), Call{Function: Function{"read_file", `{"path":"ok"}`}}); got != "ok" {
		t.Fatal(got)
	}
	mustRegister(t, r, Tool{spec("panic"), func(context.Context, json.RawMessage) (string, error) { panic("boom") }})
	if got := r.execute(context.Background(), Call{Function: Function{"panic", "{}"}}); !strings.Contains(got, "panic") {
		t.Fatal(got)
	}
	if err := r.Register(Tool{spec("panic"), func(context.Context, json.RawMessage) (string, error) { return "", nil }}); err == nil {
		t.Fatal("duplicate")
	}
}
func TestCompact(t *testing.T) {
	ms := []Message{{Role: "system", Content: "rules"}, {Role: "user", Content: strings.Repeat("x", 2000)}, {Role: "assistant", ToolCalls: []Call{{"x", "function", Function{"x", "{}"}}}}, {Role: "tool", ToolCallID: "x", Content: "result"}, {Role: "assistant", Content: "answer"}, {Role: "user", Content: "new"}}
	got, err := compact(ms, 1024)
	if err != nil || len(got) != 2 || got[0].Role != "system" || got[1].Content != "new" {
		t.Fatal(got, err)
	}
	if _, err = compact([]Message{{Role: "user", Content: strings.Repeat("x", 2000)}}, 1024); err == nil {
		t.Fatal("budget ignored")
	}
}
func TestSubagent(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []Message, specs []ToolSpec, _ func(string) error) (Message, Usage, error) {
		depth, _ := ctx.Value(depthKey{}).(int)
		if depth >= 1 {
			for _, s := range specs {
				if s.Function.Name == "subagent" {
					t.Error("depth tool exposed")
				}
			}
			return Message{Role: "assistant", Content: "child result"}, Usage{}, nil
		}
		if len(ms) == 1 {
			return Message{Role: "assistant", ToolCalls: []Call{{"c", "function", Function{"subagent", `{"task":"child"}`}}}}, Usage{}, nil
		}
		if ms[2].Content != "child result" {
			t.Error(ms)
		}
		return Message{Role: "assistant", Content: "parent result"}, Usage{}, nil
	}))
	e.Options.MaxDepth = 1
	ms, err := e.Run(context.Background(), "parent", "task", nil)
	if err != nil || ms[len(ms)-1].Content != "parent result" {
		t.Fatal(ms, err)
	}
	e.children <- struct{}{}
	e.children <- struct{}{}
	if got := e.subagent(context.Background(), Call{Function: Function{Arguments: `{"task":"x"}`}}, 0); !strings.Contains(got, "concurrency") {
		t.Fatal(got)
	}
	<-e.children
	<-e.children
	if got := e.subagent(context.Background(), Call{}, 1); !strings.Contains(got, "depth") {
		t.Fatal(got)
	}
}
func TestHTTPAndConcurrentSessions(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []Message, _ []ToolSpec, emit func(string) error) (Message, Usage, error) {
		if err := emit("ok"); err != nil {
			return Message{}, Usage{}, err
		}
		return Message{Role: "assistant", Content: "ok"}, Usage{}, nil
	}))
	h := Handler(e, "token")
	for _, tc := range []struct {
		body string
		code int
	}{{`{"input":"hi","stream":true}`, 200}, {`{"input":"hi"}`, 200}, {`{"input":""}`, 400}, {`{"input":"hi","unknown":1}`, 400}, {`{"input":"hi"} {}`, 400}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/v1/sessions/s/runs", strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer token")
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code, w.Body.String())
		}
		if strings.Contains(tc.body, "true") && !strings.Contains(w.Body.String(), "event: done") {
			t.Fatal(w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/sessions/s", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.Run(context.Background(), "same", "hi", nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	ms, err := e.Store.Snapshot("same")
	if err != nil || len(ms) != 16 {
		t.Fatal(len(ms), err)
	}
}
func TestMCPHelper(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "--mcp-helper" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			os.Exit(2)
		}
		if len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "test", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "echo", "description": "echo", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]string{"type": "text", "text": "hello MCP"}}}
		default:
			os.Exit(3)
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		fmt.Println(string(b))
	}
	os.Exit(0)
}
func TestMCPStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := NewRegistry()
	m, err := StartMCP(ctx, MCPConfig{"test", exe, []string{"-test.run=^TestMCPHelper$", "--", "--mcp-helper"}}, r)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if len(r.Specs()) != 1 || r.Specs()[0].Function.Name != "test__echo" {
		t.Fatal(r.Specs())
	}
	text := r.execute(ctx, Call{Function: Function{"test__echo", "{}"}})
	if !strings.Contains(text, "hello MCP") {
		t.Fatal(text)
	}
	if _, err := StartMCP(ctx, MCPConfig{"bad", "relative", nil}, NewRegistry()); err == nil {
		t.Fatal("relative command accepted")
	}
}

func TestInFlightCancellation(t *testing.T) {
	started := make(chan struct{})
	e := newTestEngine(t, modelFunc(func(ctx context.Context, _ []Message, _ []ToolSpec, _ func(string) error) (Message, Usage, error) {
		close(started)
		<-ctx.Done()
		return Message{}, Usage{}, ctx.Err()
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
	unlock, err := e.Store.lock("busy")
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
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []Message, _ []ToolSpec, _ func(string) error) (Message, Usage, error) {
		if len(ms) == 1 {
			return Message{Role: "assistant", ToolCalls: []Call{{"slow", "function", Function{"slow", "{}"}}}}, Usage{}, nil
		}
		if !strings.Contains(ms[2].Content, "deadline") {
			t.Error(ms[2])
		}
		return Message{Role: "assistant", Content: "handled"}, Usage{}, nil
	}))
	e.Options.ToolTimeout = 10 * time.Millisecond
	mustRegister(t, e.Tools, Tool{spec("slow"), func(ctx context.Context, _ json.RawMessage) (string, error) { <-ctx.Done(); return "", ctx.Err() }})
	if _, err := e.Run(context.Background(), "slow", "hi", nil); err != nil {
		t.Fatal(err)
	}
}
func TestOpenAIJSONAndHTTPError(t *testing.T) {
	var status atomic.Int32
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"JSON fallback"}}],"usage":{"total_tokens":9}}`)
	}))
	defer srv.Close()
	o := &OpenAI{BaseURL: srv.URL, Model: "x"}
	m, u, err := o.Complete(context.Background(), nil, nil, nil)
	if err != nil || m.Content != "JSON fallback" || u.Total != 9 {
		t.Fatal(m, u, err)
	}
	status.Store(429)
	if _, _, err = o.Complete(context.Background(), nil, nil, nil); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatal(err)
	}
}
