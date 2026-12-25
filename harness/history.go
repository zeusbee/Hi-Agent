package harness

import "context"

// RunHistory runs the bounded loop without disk transactions or session locks.
// The caller owns history and must serialize access to its own conversation.
// Tools may still have external side effects; cancellation does not undo them.
func (e *Engine) RunHistory(ctx context.Context, history []Message, sink Sink) ([]Message, error) {
	if sink == nil {
		sink = func(Event) error { return nil }
	}
	return e.loop(ctx, append([]Message(nil), history...), sink)
}

// Execute invokes one registered tool with the same error/panic/output handling
// used by Engine. The caller supplies any deadline and concurrency limits.
func (r *Registry) Execute(ctx context.Context, call Call) string {
	return r.execute(ctx, call)
}
