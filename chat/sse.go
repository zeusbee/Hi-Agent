package chat

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"io"
	"sort"
	"strings"
)

func parseSSE(r io.Reader, emit func(string) error) (core.Message, core.Usage, error) {
	m := core.Message{Role: "assistant"}
	var usage core.Usage
	calls := map[int]*core.Call{}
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
			Usage   *core.Usage     `json:"usage"`
			Choices []struct {
				Index  int     `json:"index"`
				Finish *string `json:"finish_reason"`
				Delta  struct {
					Content string `json:"content"`
					Tools   []struct {
						Index    int           `json:"index"`
						ID       string        `json:"id"`
						Type     string        `json:"type"`
						Function core.Function `json:"function"`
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
					t = &core.Call{Type: "function"}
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
