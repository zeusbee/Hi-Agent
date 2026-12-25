package chat

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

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
