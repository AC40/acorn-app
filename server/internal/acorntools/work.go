package acorntools

import (
	"cmp"
	"context"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type workView struct {
	ID     string   `json:"id"`
	Job    string   `json:"job"`
	State  string   `json:"state"`
	Time   string   `json:"time"`
	Steps  int      `json:"steps"`
	Latest []string `json:"latest"`
}

// workTools let a front session (engine/front.go) see and steer what the bot
// works on in its chat at the same time.
func (p *Provider) workTools() []tools.Tool {
	type workArgs struct {
		ID      string `json:"id"`
		Text    string `json:"text"`
		Message string `json:"message"`
	}
	id := tools.Str("The id of the work, when more than one thing runs.")
	return []tools.Tool{
		{
			Name: "work_read", Class: reads, Answer: tools.Kept,
			Description: "See what you work on in this chat right now, in your other session: the job, for how long, and the latest steps.",
			InputSchema: tools.Schema(tools.Props{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				var vs []workView
				for _, w := range p.Engine.ChatWorks(ctx, p.Engine.PlaceOfCall(ctx, call).Session) {
					vs = append(vs, workView{ID: w.ID, Job: w.Title, State: w.State, Time: taskAge(w.StartedAt, domain.Now()), Steps: w.Steps, Latest: w.LastSteps})
				}
				if len(vs) == 0 {
					return tools.Text("Nothing else runs in the chat now; what ran has ended, and its answer is in the chat."), nil
				}
				return jsonResult(vs), nil
			}),
		},
		{
			Name: "work_message", Class: works, Answer: tools.Clean,
			Description: "Give the work that runs in your other session something new to take into account: a correction, an addition, an answer it needs. It goes on with it.",
			InputSchema: tools.Schema(tools.Props{"text": tools.Str("What it should know or do now, complete: it did not read what the user wrote here."), "id": id}, "text"),
			Handler: handler(func(ctx context.Context, call tools.Call, a workArgs) (tools.Result, error) {
				now, err := p.Engine.MessageWork(ctx, p.Engine.PlaceOfCall(ctx, call).Session, a.ID, cmp.Or(a.Text, a.Message))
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
			Name: "work_stop", Class: works, Answer: tools.Clean,
			Description: "Stop the work that runs in your other session, when the user wants that. What it did so far stays.",
			InputSchema: tools.Schema(tools.Props{"id": id}),
			Handler: handler(func(ctx context.Context, call tools.Call, a workArgs) (tools.Result, error) {
				if err := p.Engine.StopWorkOf(p.Engine.PlaceOfCall(ctx, call).Session, a.ID); err != nil {
					return tools.Result{}, taskErr(err)
				}
				return tools.Text("It stops now."), nil
			}),
		},
	}
}
