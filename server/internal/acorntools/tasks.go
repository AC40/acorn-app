package acorntools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// TaskManager runs background tasks (engine.Engine).
type TaskManager interface {
	StartTasks(ctx context.Context, req engine.TaskStart) ([]domain.Task, error)
	Tasks(ctx context.Context, f store.TaskFilter) ([]domain.Task, error)
	ReadTask(ctx context.Context, botID, groupID, id string) (domain.Task, error)
	MessageTask(ctx context.Context, botID, id string, m engine.MessageInput) (domain.Item, error)
	StopTask(ctx context.Context, id, by string) (domain.Task, error)
	StopTasks(ctx context.Context, f store.TaskFilter, by string) (int, error)
	ChatWorks(ctx context.Context, botID, session string) []engine.ChatWork
	MessageWork(ctx context.Context, botID, session, id, text string) (now bool, err error)
	StopWorkOf(botID, session, id string) error
}

const inTask = "You are in a background task yourself and cannot start or steer others. Do the work in this session."

// callTask returns the background task whose session made the call.
func (p *Provider) callTask(ctx context.Context, call tools.Call) (domain.Task, bool) {
	if call.TaskID == "" {
		return domain.Task{}, false
	}
	t, err := p.Store.Task(ctx, call.TaskID)
	return t, err == nil && t.WorkerID == call.BotID
}

func taskAge(from, to time.Time) string {
	d := to.Sub(from).Round(time.Second)
	if d >= time.Hour {
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	if d >= time.Minute {
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func taskView(t domain.Task) map[string]any {
	v := map[string]any{"id": t.ID, "title": t.Title, "state": t.State}
	if t.Activity != "" {
		v["activity"] = t.Activity
	}
	if t.Steps > 0 {
		v["steps"] = t.Steps
	}
	if t.StartedAt != nil {
		v["time"] = taskAge(*t.StartedAt, *cmp.Or(t.FinishedAt, domain.Ptr(domain.Now())))
	}
	if t.State == domain.TaskWaiting {
		v["note"] = "It waits for the user to answer a request."
	}
	if t.Error != nil {
		v["problem"] = *t.Error
	}
	if t.StoppedBy != "" {
		v["stoppedBy"] = t.StoppedBy
	}
	return v
}

func (p *Provider) taskTools(self domain.Bot) []tools.Tool {
	type startArgs struct {
		Tasks  []domain.TaskSpec `json:"tasks"`
		Report string            `json:"report"`
		// One task without the list around it, as agents guess it.
		domain.TaskSpec
	}
	type listArgs struct {
		State string `json:"state"`
	}
	// Agents that load schemas late guess these names on the first call.
	type idArgs struct {
		ID     string `json:"id"`
		TaskID string `json:"taskId"`
		Task   string `json:"task"`
	}
	type msgArgs struct {
		idArgs
		Text    string `json:"text"`
		Message string `json:"message"`
	}
	type stopArgs struct {
		idArgs
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	spec := map[string]any{
		"title":  str("Short name the user sees, 2 to 6 words, e.g. \"Compare train prices\"."),
		"prompt": str("The whole job, written so that it can be understood without this chat: the goal, what is known, what to leave alone, and what the final answer must hold."),
		"context": enum("\"chat\" gives the task the recent messages of this chat as background; \"none\" does not. Default: chat for your own tasks from the chat with the user, else none.",
			"chat", "none"),
		"brain": map[string]any{"type": "object", "description": "Optional other brain: {kind: \"acp\", agentId, model?} or {kind: \"api\", provider, model}. Default: the bot's own brain.",
			"properties": map[string]any{"kind": enum("acp or api", "acp", "api"), "agentId": str("ACP agent id"),
				"provider": str("API provider id"), "model": str("Model id")}},
	}
	if self.Permissions.Shell {
		spec["command"] = str("Instead of prompt: a shell command that runs on your computer without a brain (a build, a download, a long script). You get its exit code and the end of its output.")
		spec["timeoutMinutes"] = num("For a command: end it after this many minutes (default 120, at most 1440).")
	}
	if self.Permissions.MessageBots {
		spec["bot"] = str("Give the job to this bot (@handle): it works with its own instructions, files and connections, beside its chat. Default: you.")
	}
	return []tools.Tool{
		{
			Name: "task_start", Kind: "acorn", Annotations: writes(),
			Description: "Start one or more background tasks. They run at the same time, each in a session of its own, while you stay free to talk. This returns at once. When all of them have ended, their results wake you as a new message, so do not wait or poll. The user sees each task live.",
			InputSchema: obj(map[string]any{
				"tasks": map[string]any{"type": "array", "minItems": 1, "maxItems": domain.TaskMaxPerCall,
					"items": map[string]any{"type": "object", "properties": spec, "required": []string{"title"}}},
				"report": enum("all (default): one wake-up with every result. each: a wake-up for each task as it ends.", domain.ReportAll, domain.ReportEach),
			}, "tasks"),
			Handler: handler(func(ctx context.Context, call tools.Call, a startArgs) (tools.Result, error) {
				if call.TaskID != "" {
					return tools.Error(inTask), nil
				}
				group := ""
				if g, ok := p.callGroup(ctx, call); ok {
					group = g.ID
				}
				if len(a.Tasks) == 0 && a.Prompt+a.Command != "" {
					a.Tasks = []domain.TaskSpec{a.TaskSpec}
				}
				for i, t := range a.Tasks {
					// A job out of the chat with the user is easier to understand
					// with it. Another bot reads the chat only when that is asked for.
					if t.Context == "" && t.Command == "" && t.Bot == "" && group == "" && call.RoutineID == "" {
						a.Tasks[i].Context = "chat"
					}
				}
				ts, err := p.Tasks.StartTasks(ctx, engine.TaskStart{OwnerID: call.BotID, GroupID: group, Specs: a.Tasks, Report: a.Report})
				if err != nil {
					return tools.Result{}, taskErr(err)
				}
				var b strings.Builder
				queued := 0
				for _, t := range ts {
					fmt.Fprintf(&b, "%s: %s (%s)\n", t.ID, t.Title, t.State)
					if t.State == domain.TaskQueued {
						queued++
					}
				}
				if queued > 0 {
					fmt.Fprintf(&b, "%d of them wait for a free place and start by themselves.\n", queued)
				}
				b.WriteString("Started. The results come to you as a new message. Tell the user in one short sentence what you do now, then go on with other work or end your turn.")
				return tools.Text(b.String()), nil
			}),
		},
		{
			Name: "task_list", Kind: "acorn", Annotations: readOnly(),
			Description: "List your background tasks: the open ones with what they do now, and the latest that ended.",
			InputSchema: obj(map[string]any{"state": enum("open, ended or all (default)", "open", "ended", "all")}),
			Handler: handler(func(ctx context.Context, call tools.Call, a listArgs) (tools.Result, error) {
				f := store.TaskFilter{OwnerID: call.BotID, Limit: 30}
				switch a.State {
				case "open":
					f.States = []string{domain.TaskQueued, domain.TaskRunning}
				case "ended":
					f.States = []string{domain.TaskDone, domain.TaskFailed, domain.TaskStopped}
				}
				ts, err := p.Tasks.Tasks(ctx, f)
				if err != nil {
					return tools.Result{}, err
				}
				if len(ts) == 0 {
					return tools.Text("There are no such tasks."), nil
				}
				vs := make([]map[string]any, len(ts))
				for i, t := range ts {
					vs[i] = taskView(t)
				}
				return jsonResult(vs), nil
			}),
		},
		{
			Name: "task_read", Kind: "acorn", Annotations: readOnly(),
			Description: "Read one background task: its state, its last steps, and its whole result when it has ended. Use it when the user asks how a task is going, not to wait for it.",
			InputSchema: obj(map[string]any{"id": str("Task id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				group := ""
				if g, ok := p.callGroup(ctx, call); ok {
					group = g.ID
				}
				t, err := p.Tasks.ReadTask(ctx, call.BotID, group, cmp.Or(a.ID, a.TaskID, a.Task))
				if err != nil {
					return tools.Result{}, taskErr(err)
				}
				v := taskView(t)
				v["prompt"] = domain.Truncate(t.Prompt, 1500)
				if t.Result != nil {
					v["result"] = *t.Result
				}
				if steps := p.lastSteps(ctx, t, 12); len(steps) > 0 && (t.Result == nil || t.State != domain.TaskDone) {
					v["lastSteps"] = steps
				}
				return jsonResult(v), nil
			}),
		},
		{
			Name: "task_message", Kind: "acorn", Annotations: writes(),
			Description: "Write to a background task. A running one reads it at once and changes direction; one that ended goes on with more work in the same session and reports again.",
			InputSchema: obj(map[string]any{"id": str("Task id."), "text": str("What it should know or do.")}, "id", "text"),
			Handler: handler(func(ctx context.Context, call tools.Call, a msgArgs) (tools.Result, error) {
				if call.TaskID != "" {
					return tools.Error(inTask), nil
				}
				if _, err := p.Tasks.MessageTask(ctx, call.BotID, cmp.Or(a.ID, a.TaskID, a.Task), engine.MessageInput{Text: cmp.Or(a.Text, a.Message)}); err != nil {
					return tools.Result{}, taskErr(err)
				}
				return tools.Text("The task has your message. Its result will wake you."), nil
			}),
		},
		{
			Name: "task_stop", Kind: "acorn", Annotations: writes(),
			Description: "Stop background tasks: one (id), several (ids) or all of yours (all: true). What they did so far stays readable with task_read.",
			InputSchema: obj(map[string]any{"id": str("Task id."), "ids": map[string]any{"type": "array", "items": str("Task id")},
				"all": boolean("Stop all your open tasks.")}),
			Handler: handler(func(ctx context.Context, call tools.Call, a stopArgs) (tools.Result, error) {
				if call.TaskID != "" {
					return tools.Error(inTask), nil
				}
				if a.All {
					n, err := p.Tasks.StopTasks(ctx, store.TaskFilter{OwnerID: call.BotID}, "bot")
					if err != nil {
						return tools.Result{}, err
					}
					return tools.Text(fmt.Sprintf("Stopped %d tasks.", n)), nil
				}
				ids := a.IDs
				if id := cmp.Or(a.ID, a.TaskID, a.Task); id != "" {
					ids = append(ids, id)
				}
				if len(ids) == 0 {
					return tools.Error("Give id, ids or all: true."), nil
				}
				var b strings.Builder
				for _, id := range ids {
					t, err := p.Store.Task(ctx, id)
					switch {
					case err != nil || t.OwnerID != call.BotID:
						fmt.Fprintf(&b, "%s: not a task of yours\n", id)
					case t.Ended():
						fmt.Fprintf(&b, "%s: had ended already (%s)\n", t.Title, t.State)
					default:
						if _, err := p.Tasks.StopTask(ctx, id, "bot"); err != nil {
							return tools.Result{}, err
						}
						fmt.Fprintf(&b, "%s: stopped\n", t.Title)
					}
				}
				return tools.Text(strings.TrimSpace(b.String())), nil
			}),
		},
	}
}

// taskErr takes the prefix off an error the model should read.
func taskErr(err error) error {
	if errors.Is(err, engine.ErrBadTask) {
		return errors.New(strings.TrimPrefix(err.Error(), engine.ErrBadTask.Error()+": "))
	}
	return err
}

// lastSteps are the newest steps of a task, oldest first, one line each.
func (p *Provider) lastSteps(ctx context.Context, t domain.Task, n int) []string {
	items, err := p.Store.ItemsByKind(ctx, t.ThreadID, []string{domain.KindToolCall, domain.KindAssistantMessage, domain.KindError}, 0, n)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		text := strings.Join(strings.Fields(domain.Deref(it.Text)), " ")
		if text == "" {
			continue
		}
		what := map[string]string{domain.KindToolCall: "step", domain.KindAssistantMessage: "said", domain.KindError: "error"}[it.Kind]
		if it.Kind == domain.KindToolCall && it.Status == domain.ItemError {
			what = "failed step"
		}
		out = append(out, what+": "+domain.Truncate(text, 300))
	}
	return out
}
