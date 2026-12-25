package engine

import (
	"context"
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"strings"
)

func (e *Engine) Run(ctx context.Context, id, input string, sink Sink) ([]core.Message, error) {
	if strings.TrimSpace(input) == "" {
		return nil, errors.New("empty input")
	}
	unlock, err := e.Store.LockContext(ctx, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	history, err := e.Store.Recover(id)
	if err != nil {
		return nil, err
	}
	if err = e.Store.Append(id, core.Event{Type: "begin"}); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = e.Store.Recover(id)
		}
	}()
	emit := func(ev core.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.Store.Append(id, ev); err != nil {
			return err
		}
		if sink != nil {
			return sink(ev)
		}
		return nil
	}
	history = append(history, core.Message{Role: "user", Content: input})
	result, err := e.loop(ctx, history, emit)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = e.Store.Append(id, core.Event{Type: "commit", Messages: result}); err != nil {
		return nil, err
	}
	committed = true
	return result, nil
}
