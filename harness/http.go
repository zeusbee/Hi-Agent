package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Handler serves a deliberately small, versioned protocol (not OpenAI's server protocol).
// The provider client is OpenAI-compatible; the public API exposes sessions and agent events.
func Handler(e *Engine, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200); _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		ms, err := e.Store.Snapshot(r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"messages": ms})
	})
	mux.HandleFunc("POST /v1/sessions/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validID.MatchString(id) {
			http.Error(w, "invalid session ID", 400)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		defer r.Body.Close()
		var p struct {
			Input  string `json:"input"`
			Stream bool   `json:"stream"`
		}
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(&p); err != nil {
			http.Error(w, "invalid request JSON", 400)
			return
		}
		if err := d.Decode(new(any)); err != io.EOF {
			http.Error(w, "expected one JSON object", 400)
			return
		}
		if strings.TrimSpace(p.Input) == "" {
			http.Error(w, "empty input", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		if !p.Stream {
			ms, err := e.Run(ctx, id, p.Input, nil)
			if err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": ms})
			return
		}
		if _, ok := w.(http.Flusher); !ok {
			http.Error(w, "stream unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		rc := http.NewResponseController(w)
		send := func(ev Event) error {
			_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
			b, err := json.Marshal(ev)
			if err != nil {
				return err
			}
			if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b); err != nil {
				return err
			}
			return rc.Flush()
		}
		_, err := e.Run(ctx, id, p.Input, send)
		if err != nil {
			_ = send(Event{Type: "error", Text: err.Error()})
			return
		}
		_ = send(Event{Type: "done"})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", 401)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
