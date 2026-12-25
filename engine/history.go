package engine

import (
	"context"
	"github.com/zeusbee/Hi-Agent/core"
)

// RunHistory runs the bounded loop without disk transactions or session locks.
// The caller owns history and must serialize access to its own conversation.
// Tools may still have external side effects; cancellation does not undo them.
func (e *Engine) RunHistory(ctx context.Context, history []core.Message, sink Sink) ([]core.Message, error) {
	if sink == nil {
		sink = func(core.Event) error { return nil }
	}
	return e.loop(ctx, append([]core.Message(nil), history...), sink)
}
