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

const inTask = "You are in a background task yourself and cannot start or steer others. Do the work in this session."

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

// taskView is a background task as a bot reads it. task_list leaves out the
// job and its result.
type taskView struct {
	ID        string           `json:"id"`
	Title     string           `json:"title"`
	State     domain.TaskState `json:"state"`
	Activity  string           `json:"activity,omitempty"`
	Steps     int              `json:"steps,omitempty"`
	Time      string           `json:"time,omitempty"`
	Note      string           `json:"note,omitempty"`
	Problem   string           `json:"problem,omitempty"`
	StoppedBy string           `json:"stoppedBy,omitempty"`
	Prompt    string           `json:"prompt,omitempty"`
	Result    *string          `json:"result,omitempty"`
	LastSteps []string         `json:"lastSteps,omitempty"`
}

func viewTask(t domain.Task) taskView {
	v := taskView{ID: t.ID, Title: t.Title, State: t.State, Activity: t.Activity, Steps: t.Steps, Problem: domain.Deref(t.Error), StoppedBy: t.StoppedBy}
	if t.StartedAt != nil {
		v.Time = taskAge(*t.StartedAt, *cmp.Or(t.FinishedAt, domain.Ptr(domain.Now())))
	}
	if t.State == domain.TaskWaiting {
		v.Note = "It waits for the user to answer a request."
	}
	return v
}

func (p *Provider) taskTools(self domain.Bot) []tools.Tool {
	type startArgs struct {
		Tasks  []domain.TaskSpec `json:"tasks"`
		Report domain.TaskReport `json:"report"`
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
		"title":  tools.Str("Short name the user sees, 2 to 6 words, e.g. \"Compare train prices\"."),
		"prompt": tools.Str("The whole job, written so that it can be understood without this chat: the goal, what is known, what to leave alone, and what the final answer must hold."),
		"context": tools.Enum("\"chat\" gives the task the recent messages of this chat as background; \"none\" does not. Default: chat for your own tasks from the chat with the user, else none.",
			"chat", "none"),
		"brain": map[string]any{"type": "object", "description": "Optional other brain: {kind: \"acp\", agentId, model?} or {kind: \"api\", provider, model}. Default: the bot's own brain.",
			"properties": map[string]any{"kind": tools.Enum("acp or api", "acp", "api"), "agentId": tools.Str("ACP agent id"),
				"provider": tools.Str("API provider id"), "model": tools.Str("Model id")}},
	}
	if self.Permissions.Shell {
		spec["command"] = tools.Str("Instead of prompt: a shell command that runs on your computer without a brain (a build, a download, a long script). You get its exit code and the end of its output.")
		spec["timeoutMinutes"] = tools.Num("For a command: end it after this many minutes (default 120, at most 1440).")
	}
	if self.Permissions.MessageBots {
		spec["bot"] = tools.Str("Give the job to this bot (@handle): it works with its own instructions, files and connections, beside its chat. Default: you.")
	}
	return []tools.Tool{
		{
			Name: "task_start", Class: works, Answer: tools.Clean,
			Description: "Start one or more background tasks. They run at the same time, each in a session of its own, while you stay free to talk. This returns at once. When all of them have ended, their results wake you as a new message, so do not wait or poll. The user sees each task live.",
			InputSchema: tools.Schema(tools.Props{
				"tasks": map[string]any{"type": "array", "minItems": 1, "maxItems": domain.TaskMaxPerCall,
					"items": map[string]any{"type": "object", "properties": spec, "required": []string{"title"}}},
				"report": tools.Enum("all (default): one wake-up with every result. each: a wake-up for each task as it ends.", domain.ReportAll, domain.ReportEach),
			}, "tasks"),
			Handler: handler(func(ctx context.Context, call tools.Call, a startArgs) (tools.Result, error) {
				if call.TaskID() != "" {
					return tools.Error(inTask), nil
				}
				group := p.Engine.PlaceOfCall(ctx, call).Group.ID
				if len(a.Tasks) == 0 && a.Prompt+a.Command != "" {
					a.Tasks = []domain.TaskSpec{a.TaskSpec}
				}
				for i, t := range a.Tasks {
					// A job out of the chat with the user is easier to understand
					// with it. Another bot reads the chat only when that is asked for.
					if t.Context == "" && t.Command == "" && t.Bot == "" && group == "" && call.RoutineID() == "" {
						a.Tasks[i].Context = "chat"
					}
				}
				ts, err := p.Engine.StartTasks(ctx, engine.TaskStart{OwnerID: call.BotID, GroupID: group, Specs: a.Tasks, Report: a.Report})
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
			Name: "task_list", Class: reads, Answer: tools.Kept,
			Description: "List your background tasks: the open ones with what they do now, and the latest that ended.",
			InputSchema: tools.Schema(tools.Props{"state": tools.Enum("open, ended or all (default)", "open", "ended", "all")}),
			Handler: handler(func(ctx context.Context, call tools.Call, a listArgs) (tools.Result, error) {
				f := store.TaskFilter{OwnerID: call.BotID, Limit: 30}
				switch a.State {
				case "open":
					f.States = []domain.TaskState{domain.TaskQueued, domain.TaskRunning}
				case "ended":
					f.States = []domain.TaskState{domain.TaskDone, domain.TaskFailed, domain.TaskStopped}
				}
				ts, err := p.Engine.Tasks(ctx, f)
				if err != nil {
					return tools.Result{}, err
				}
				if len(ts) == 0 {
					return tools.Text("There are no such tasks."), nil
				}
				vs := make([]taskView, len(ts))
				for i, t := range ts {
					vs[i] = viewTask(t)
				}
				return jsonResult(vs), nil
			}),
		},
		{
			Name: "task_read", Class: reads, Answer: tools.Kept,
			Description: "Read one background task: its state, its last steps, and its whole result when it has ended. Use it when the user asks how a task is going, not to wait for it.",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Task id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				group := p.Engine.PlaceOfCall(ctx, call).Group.ID
				t, err := p.Engine.ReadTask(ctx, call.BotID, group, cmp.Or(a.ID, a.TaskID, a.Task))
				if err != nil {
					return tools.Result{}, taskErr(err)
				}
				v := viewTask(t)
				v.Prompt, v.Result = domain.Truncate(t.Prompt, 1500), t.Result
				if t.Result == nil || t.State != domain.TaskDone {
					v.LastSteps = p.lastSteps(ctx, t, 12)
				}
				return jsonResult(v), nil
			}),
		},
		{
			Name: "task_message", Class: works, Answer: tools.Clean,
			Description: "Write to a background task. A running one reads it at once and changes direction; one that ended goes on with more work in the same session and reports again.",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Task id."), "text": tools.Str("What it should know or do.")}, "id", "text"),
			Handler: handler(func(ctx context.Context, call tools.Call, a msgArgs) (tools.Result, error) {
				if call.TaskID() != "" {
					return tools.Error(inTask), nil
				}
				if _, err := p.Engine.MessageTask(ctx, call.BotID, cmp.Or(a.ID, a.TaskID, a.Task), engine.MessageInput{Text: cmp.Or(a.Text, a.Message)}); err != nil {
					return tools.Result{}, taskErr(err)
				}
				return tools.Text("The task has your message. Its result will wake you."), nil
			}),
		},
		{
			Name: "task_stop", Class: works, Answer: tools.Clean,
			Description: "Stop background tasks: one (id), several (ids) or all of yours (all: true). What they did so far stays readable with task_read.",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Task id."), "ids": map[string]any{"type": "array", "items": tools.Str("Task id")},
				"all": tools.Flag("Stop all your open tasks.")}),
			Handler: handler(func(ctx context.Context, call tools.Call, a stopArgs) (tools.Result, error) {
				if call.TaskID() != "" {
					return tools.Error(inTask), nil
				}
				if a.All {
					n, err := p.Engine.StopTasks(ctx, store.TaskFilter{OwnerID: call.BotID}, "bot")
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
						if _, err := p.Engine.StopTask(ctx, id, "bot"); err != nil {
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
	items, err := p.Store.ItemsByKind(ctx, t.ThreadID, []domain.ItemKind{domain.KindToolCall, domain.KindAssistantMessage, domain.KindError}, 0, n)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		text := strings.Join(strings.Fields(domain.Deref(it.Text)), " ")
		if text == "" {
			continue
		}
		what := map[domain.ItemKind]string{domain.KindToolCall: "step", domain.KindAssistantMessage: "said", domain.KindError: "error"}[it.Kind]
		if it.Kind == domain.KindToolCall && it.Status == domain.ItemError {
			what = "failed step"
		}
		out = append(out, what+": "+domain.Truncate(text, 300))
	}
	return out
}
