// Package harness implements a small, bounded agent runtime.
package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

type Function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type Call struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function Function `json:"function"`
}
type Message struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCalls  []Call `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}
type Usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}
type ToolSpec struct {
	Type     string     `json:"type"`
	Function Definition `json:"function"`
}
type Definition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}
type Model interface {
	Complete(context.Context, []Message, []ToolSpec, func(string) error) (Message, Usage, error)
}

// OpenAI speaks chat/completions; BaseURL includes /v1, never the full endpoint.
type OpenAI struct {
	BaseURL, APIKey, Model string
	Client                 *http.Client
}

func (o *OpenAI) Complete(ctx context.Context, messages []Message, tools []ToolSpec, emit func(string) error) (Message, Usage, error) {
	var zero Message
	var usage Usage
	body, err := json.Marshal(map[string]any{"model": o.Model, "messages": messages, "tools": tools, "stream": true, "stream_options": map[string]bool{"include_usage": true}})
	if err != nil {
		return zero, usage, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(o.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return zero, usage, err
	}
	req.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return zero, usage, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return zero, usage, fmt.Errorf("model HTTP %d: %s", resp.StatusCode, b)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		var v struct {
			Choices []struct {
				Message Message `json:"message"`
			} `json:"choices"`
			Usage Usage `json:"usage"`
		}
		if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&v); err != nil {
			return zero, usage, err
		}
		if len(v.Choices) != 1 {
			return zero, usage, errors.New("expected one choice")
		}
		if emit != nil && v.Choices[0].Message.Content != "" {
			err = emit(v.Choices[0].Message.Content)
		}
		return v.Choices[0].Message, v.Usage, err
	}
	return parseSSE(resp.Body, emit)
}

func parseSSE(r io.Reader, emit func(string) error) (Message, Usage, error) {
	m := Message{Role: "assistant"}
	var usage Usage
	calls := map[int]*Call{}
	scanner := bufio.NewScanner(io.LimitReader(r, 16<<20))
	scanner.Buffer(make([]byte, 4096), 2<<20)
	var data []string
	done := false
	finished := false
	dispatch := func() error {
		if len(data) == 0 {
			return nil
		}
		raw := strings.Join(data, "\n")
		data = nil
		if raw == "[DONE]" {
			done = true
			return nil
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Usage   *Usage          `json:"usage"`
			Choices []struct {
				Index  int     `json:"index"`
				Finish *string `json:"finish_reason"`
				Delta  struct {
					Content string `json:"content"`
					Tools   []struct {
						Index    int      `json:"index"`
						ID       string   `json:"id"`
						Type     string   `json:"type"`
						Function Function `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(raw), &chunk); err != nil {
			return fmt.Errorf("SSE JSON: %w", err)
		}
		if len(chunk.Error) > 0 {
			return fmt.Errorf("model error: %s", chunk.Error)
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		for _, c := range chunk.Choices {
			if c.Index != 0 {
				continue
			}
			if c.Finish != nil {
				if *c.Finish != "stop" && *c.Finish != "tool_calls" {
					return fmt.Errorf("incomplete finish: %s", *c.Finish)
				}
				finished = true
			}
			m.Content += c.Delta.Content
			if emit != nil && c.Delta.Content != "" {
				if err := emit(c.Delta.Content); err != nil {
					return err
				}
			}
			for _, d := range c.Delta.Tools {
				if d.Index < 0 || d.Index >= 128 {
					return errors.New("tool index out of range")
				}
				t := calls[d.Index]
				if t == nil {
					t = &Call{Type: "function"}
					calls[d.Index] = t
				}
				t.ID += d.ID
				t.Function.Name += d.Function.Name
				t.Function.Arguments += d.Function.Arguments
			}
		}
		return nil
	}
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if err := dispatch(); err != nil {
				return m, usage, err
			}
			if done {
				break
			}
		} else if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := scanner.Err(); err != nil {
		return m, usage, err
	}
	if !done {
		if err := dispatch(); err != nil {
			return m, usage, err
		}
	}
	if !done || !finished {
		return m, usage, errors.New("truncated SSE (missing finish or DONE)")
	}
	indexes := make([]int, 0, len(calls))
	for i := range calls {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	ids := map[string]bool{}
	for _, i := range indexes {
		c := calls[i]
		if c.ID == "" || c.Function.Name == "" || !json.Valid([]byte(c.Function.Arguments)) || ids[c.ID] {
			return m, usage, errors.New("invalid aggregated tool call")
		}
		ids[c.ID] = true
		m.ToolCalls = append(m.ToolCalls, *c)
	}
	return m, usage, nil
}
