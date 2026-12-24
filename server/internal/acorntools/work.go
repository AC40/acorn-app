package acorntools

import (
	"cmp"
	"context"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// workTools let a front session (engine/front.go) see and steer what the bot
// works on in its chat at the same time.
func (p *Provider) workTools() []tools.Tool {
	type workArgs struct {
		ID      string `json:"id"`
		Text    string `json:"text"`
		Message string `json:"message"`
	}
	id := str("The id of the work, when more than one thing runs.")
	return []tools.Tool{
		{
			Name: "work_read", Kind: "acorn", Annotations: readOnly(),
			Description: "See what you work on in this chat right now, in your other session: the job, for how long, and the latest steps.",
			InputSchema: obj(map[string]any{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				var vs []map[string]any
				for _, w := range p.Tasks.ChatWorks(ctx, call.BotID, p.sessionKey(ctx, call)) {
					vs = append(vs, map[string]any{"id": w.ID, "job": w.Title, "state": w.State, "time": taskAge(w.StartedAt, domain.Now()), "steps": w.Steps, "latest": w.LastSteps})
				}
				if len(vs) == 0 {
					return tools.Text("Nothing else runs in the chat now; what ran has ended, and its answer is in the chat."), nil
				}
				return jsonResult(vs), nil
			}),
		},
		{
			Name: "work_message", Kind: "acorn", Annotations: writes(),
			Description: "Give the work that runs in your other session something new to take into account: a correction, an addition, an answer it needs. It goes on with it.",
			InputSchema: obj(map[string]any{"text": str("What it should know or do now, complete: it did not read what the user wrote here."), "id": id}, "text"),
			Handler: handler(func(ctx context.Context, call tools.Call, a workArgs) (tools.Result, error) {
				now, err := p.Tasks.MessageWork(ctx, call.BotID, p.sessionKey(ctx, call), a.ID, cmp.Or(a.Text, a.Message))
				if err != nil {
					return tools.Result{}, taskErr(err)
				}
				if now {
					return tools.Text("The running work has it and takes it into account."), nil
				}
				return tools.Text("The work cannot read a message in the middle of a turn. It reads this as soon as its turn has ended and then goes on with it. If it must not go on as it is until then, call work_stop: it then takes up your message at once and still knows what it did."), nil
			}),
		},
		{
			Name: "work_stop", Kind: "acorn", Annotations: writes(),
			Description: "Stop the work that runs in your other session, when the user wants that. What it did so far stays.",
			InputSchema: obj(map[string]any{"id": id}),
			Handler: handler(func(ctx context.Context, call tools.Call, a workArgs) (tools.Result, error) {
				if err := p.Tasks.StopWorkOf(call.BotID, p.sessionKey(ctx, call), a.ID); err != nil {
					return tools.Result{}, taskErr(err)
				}
				return tools.Text("It stops now."), nil
			}),
		},
	}
}
