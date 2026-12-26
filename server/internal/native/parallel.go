package native

import (
	"context"
	"slices"
	"sync"

	"acorn/internal/runtime"
)

// maxParallel is how many calls of one answer run at the same time.
const maxParallel = 8

// runTools runs the calls of one answer. Calls next to each other that only
// read run at the same time. Everything else runs alone and in order, so a
// read after a write in the same answer sees what was written. The results
// are in the order of the calls. anyFailed says whether one of them ran and
// failed.
func (r *Runtime) runTools(ctx context.Context, uses []Part, truncated bool) (results []Part, anyFailed bool) {
	results = make([]Part, len(uses))
	bad := make([]bool, len(uses))
	run := func(i int, ev runtime.ToolCall) {
		var res toolResult
		res, bad[i] = r.runTool(ctx, uses[i], ev, truncated)
		results[i] = resultOf(uses[i], res)
	}
	for i := 0; i < len(uses); {
		if ctx.Err() != nil {
			results[i] = resultOf(uses[i], failed("Cancelled by the user."))
			i++
			continue
		}
		end := i
		for end < len(uses) && r.onlyReads(uses[end]) {
			end++
		}
		if end <= i+1 {
			run(i, r.announce(uses[i]))
			i++
			continue
		}
		slots := make(chan struct{}, maxParallel)
		var wg sync.WaitGroup
		for k := i; k < end; k++ {
			ev := r.announce(uses[k]) // here, so that the thread shows them in order
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				run(k, ev)
			})
		}
		wg.Wait()
		i = end
	}
	return results, slices.Contains(bad, true)
}

func resultOf(u Part, res toolResult) Part {
	return Part{Type: "tool_result", ToolID: u.ToolID, Text: res.Text, IsError: res.IsError, Images: res.Images}
}

func (r *Runtime) onlyReads(u Part) bool {
	t := r.byName[u.ToolName]
	return t != nil && t.reads && !t.ask
}
