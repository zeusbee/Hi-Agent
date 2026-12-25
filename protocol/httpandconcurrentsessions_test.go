package protocol

import (
	"context"
	"encoding/json"
	"github.com/zeusbee/Hi-Agent/core"
	"github.com/zeusbee/Hi-Agent/engine"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type modelFunc func(context.Context, []core.Message, []core.ToolSpec, func(string) error) (core.Message, core.Usage, error)

func (f modelFunc) Complete(c context.Context, m []core.Message, t []core.ToolSpec, e func(string) error) (core.Message, core.Usage, error) {
	return f(c, m, t, e)
}
func newTestEngine(t *testing.T, m core.Model) *engine.Engine {
	t.Helper()
	s, err := session.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := engine.NewEngine(m, tools.NewRegistry(), s, engine.DefaultOptions())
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
func TestHTTPAndConcurrentSessions(t *testing.T) {
	e := newTestEngine(t, modelFunc(func(ctx context.Context, ms []core.Message, _ []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
		if err := emit("ok"); err != nil {
			return core.Message{}, core.Usage{}, err
		}
		return core.Message{Role: "assistant", Content: "ok"}, core.Usage{}, nil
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
