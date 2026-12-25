package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
	m, _, err := o.Complete(context.Background(), []core.Message{{Role: "user", Content: "hi"}}, nil, func(s string) error { text += s; return nil })
	if err != nil || m.Content != "hello" || text != "hello" {
		t.Fatalf("%+v %v", m, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = o.Complete(ctx, nil, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
