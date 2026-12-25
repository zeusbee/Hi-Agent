package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"io"
	"net/http"
	"strings"
	"time"
)

// OpenAI speaks chat/completions; BaseURL includes /v1, never the full endpoint.
type OpenAI struct {
	BaseURL, APIKey, Model string
	Client                 *http.Client
}

func (o *OpenAI) Complete(ctx context.Context, messages []core.Message, tools []core.ToolSpec, emit func(string) error) (core.Message, core.Usage, error) {
	var zero core.Message
	var usage core.Usage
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
				Message core.Message `json:"message"`
			} `json:"choices"`
			Usage core.Usage `json:"usage"`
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
