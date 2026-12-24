package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/store"
)

// The kinds of page buttons. A new kind is one more ActionRunner registered
// here.
func (a *App) addPageActions() {
	a.Pages.AddAction("routine", routineAction{a.Store, a.Routines})
	a.Pages.AddAction("message", messageAction{a.Store, a.Engine})
	a.Pages.AddAction("task", taskAction{a.Store, a.Engine})
}

// routineAction starts one of the routines of the page's bot.
type routineAction struct {
	st       *store.Store
	routines *routines.Service
}

func (r routineAction) find(ctx context.Context, botID, target string) (domain.Routine, error) {
	rs, err := r.st.Routines(ctx, botID)
	if err != nil {
		return domain.Routine{}, err
	}
	for _, x := range rs {
		if x.ID == target || strings.EqualFold(strings.TrimSpace(x.Name), target) {
			return x, nil
		}
	}
	return domain.Routine{}, fmt.Errorf("the bot has no routine named %q", domain.Truncate(target, 60))
}

func (r routineAction) Describe(ctx context.Context, p domain.Page, target string) (string, string, error) {
	x, err := r.find(ctx, p.BotID, target)
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("Runs the routine “%s” now:\n\n%s", x.Name, domain.Truncate(strings.TrimSpace(x.Prompt), 600)), x.ID, nil
}

func (r routineAction) Start(ctx context.Context, p domain.Page, target string) (string, error) {
	x, err := r.find(ctx, p.BotID, target)
	if err != nil {
		return "", err
	}
	run, err := r.routines.RunNow(ctx, x.ID)
	return run.ID, err
}

func (r routineAction) Status(ctx context.Context, id string) (string, string, error) {
	run, err := r.st.RoutineRun(ctx, id)
	if err != nil {
		return "", "", err
	}
	switch run.Status {
	case domain.RunRunning:
		return domain.ActionRunning, "", nil
	case domain.RunOK:
		return domain.ActionDone, "", nil
	}
	return domain.ActionFailed, domain.Deref(run.Reason), nil
}

// messageAction sends the page's bot a message from the user.
type messageAction struct {
	st  *store.Store
	eng *engine.Engine
}

const maxButtonMessage = 2000

func (m messageAction) Describe(ctx context.Context, p domain.Page, target string) (string, string, error) {
	if target == "" {
		return "", "", fmt.Errorf("the message is empty")
	}
	if len([]rune(target)) > maxButtonMessage {
		return "", "", fmt.Errorf("the message is longer than %d characters", maxButtonMessage)
	}
	b, err := m.st.Bot(ctx, p.BotID)
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("Sends %s this message from you:\n\n%s", b.Name, target), "", nil
}

func (m messageAction) Start(ctx context.Context, p domain.Page, target string) (string, error) {
	it, err := m.eng.SendUserMessage(ctx, p.BotID, engine.MessageInput{Text: target, Prepared: true}) // the bot wrote the words on its page
	return it.ID, err
}

func (m messageAction) Status(ctx context.Context, id string) (string, string, error) {
	it, err := m.st.Item(ctx, id)
	if err != nil {
		return "", "", err
	}
	if it.Status == domain.ItemCancelled {
		return domain.ActionFailed, "The message was removed before the bot read it.", nil
	}
	if it.TurnID == nil {
		return domain.ActionRunning, "", nil
	}
	t, err := m.st.Turn(ctx, *it.TurnID)
	if err != nil {
		return "", "", err
	}
	switch t.Status {
	case "running":
		return domain.ActionRunning, "", nil
	case "completed":
		return domain.ActionDone, "", nil
	case "cancelled":
		return domain.ActionFailed, "It was stopped.", nil
	}
	return domain.ActionFailed, "The bot had a problem. Its chat says what happened.", nil
}

// taskAction gives the page's bot a background task: the chat stays free,
// and its end is the end of the button's run.
type taskAction struct {
	st  *store.Store
	eng *engine.Engine
}

func (a taskAction) Describe(ctx context.Context, p domain.Page, target string) (string, string, error) {
	switch {
	case target == "":
		return "", "", errors.New("it does not say what the task is")
	case utf8.RuneCountInString(target) > maxButtonMessage:
		return "", "", fmt.Errorf("the task is longer than %d characters", maxButtonMessage)
	}
	b, err := a.st.Bot(ctx, p.BotID)
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("Gives %s this task in the background:\n\n%s", b.Name, target), "", nil
}

func (a taskAction) Start(ctx context.Context, p domain.Page, target string) (string, error) {
	prompt := fmt.Sprintf("%s\n\n(The user started this with a button on your page “%s”, name %s.)", target, p.Title, p.Name)
	ts, err := a.eng.StartTasks(ctx, engine.TaskStart{OwnerID: p.BotID, ByUser: true,
		Specs: []domain.TaskSpec{{Title: domain.Truncate(strings.Join(strings.Fields(target), " "), 60), Prompt: prompt}}})
	if err != nil {
		return "", err
	}
	return ts[0].ID, nil
}

func (a taskAction) Status(ctx context.Context, id string) (string, string, error) {
	t, err := a.st.Task(ctx, id)
	if err != nil {
		return "", "", err
	}
	switch t.State {
	case domain.TaskDone:
		return domain.ActionDone, "", nil
	case domain.TaskFailed:
		return domain.ActionFailed, domain.Deref(t.Error), nil
	case domain.TaskStopped:
		return domain.ActionFailed, "It was stopped.", nil
	}
	return domain.ActionRunning, "", nil
}

var _ = []pages.ActionRunner{routineAction{}, messageAction{}, taskAction{}}
