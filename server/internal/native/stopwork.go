package native

import (
	"context"

	"acorn/internal/runtime"
)

var _ runtime.WorkStopper = (*Runtime)(nil)

// CanStop implements runtime.WorkStopper: a shell command.
func (r *Runtime) CanStop(tc runtime.ToolCall) bool { return tc.Kind == "execute" && tc.Server == "" }

// StopWork implements runtime.WorkStopper.
func (r *Runtime) StopWork(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.work.id != id || r.work.stop == nil {
		return runtime.ErrNotRunning
	}
	r.work.stopped = true
	r.work.stop()
	return nil
}

// work is the command that runs now (tools run one after another).
type work struct {
	id      string
	stop    context.CancelFunc
	stopped bool
}

// runStoppable runs a tool so that StopWork can end it alone.
func (r *Runtime) runStoppable(ctx context.Context, t *tool, u Part) toolResult {
	if t.kind != "execute" || t.server != "" {
		return t.safely(ctx, u.Input)
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.work = work{id: u.ToolID, stop: cancel}
	r.mu.Unlock()
	res := t.safely(wctx, u.Input)
	r.mu.Lock()
	stopped := r.work.stopped
	r.work = work{}
	r.mu.Unlock()
	if stopped && ctx.Err() == nil {
		// Not a failure: the model must not look for a way around it.
		res.IsError = false
		res.Text += "\n[The user stopped this command. It did not fail. Do not start it again unless they ask; go on with the rest.]"
	}
	return res
}
