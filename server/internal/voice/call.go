package voice

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
)

// Line is something said in a call.
type Line struct {
	Role        string `json:"role"` // user | assistant
	Text        string `json:"text"`
	Interrupted bool   `json:"interrupted"`
}

// Log writes a spoken line into the bot's thread.
func (s *Service) Log(ctx context.Context, id string, l Line) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(l.Text) == "" || (l.Role != "user" && l.Role != "assistant") {
		return httpx.Invalid("A line needs a role and a text.", "")
	}
	it, err := s.d.Engine.LogCall(ctx, sess.BotID, id, l.Role, l.Text, l.Interrupted)
	if err != nil {
		return err
	}
	if l.Role == "user" {
		sess.mu.Lock()
		sess.lastUser = it.ID
		sess.mu.Unlock()
	}
	return nil
}

// Task hands work to the bot's brain and calls emit for what it does until
// the turn ends. The work goes on when ctx ends (the user hung up); the
// answer is then in the thread.
func (s *Service) Task(ctx context.Context, id, task string, emit func(TurnEvent) error) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(task) == "" {
		return httpx.Invalid("The task is empty.", "")
	}
	sess.mu.Lock()
	item := sess.lastUser
	sess.mu.Unlock()
	sub, _, _, _ := s.d.Bus.Subscribe(0, 4096)
	defer sub.Close()
	turnID, ahead, err := s.d.Engine.StartCallTask(context.WithoutCancel(ctx), sess.BotID, item, task)
	if err != nil {
		return err
	}
	if err := emit(TurnEvent{Type: EventStarted, Text: turnID, Ahead: ahead}); err != nil {
		return err
	}
	t := newTracker(sess.ThreadID, "")
	t.turnID = turnID
	return t.follow(ctx, sub, emit)
}

// News tells a call what the bot's background tasks brought: a task that was
// started in the call, or before it, can end while the user is on the line.
// It emits "started" once, then a "result" with the bot's words for each
// turn that read results, or an "error" when that turn failed. It runs until
// ctx ends.
func (s *Service) News(ctx context.Context, id string, emit func(TurnEvent) error) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sub, _, _, _ := s.d.Bus.Subscribe(0, 4096)
	defer sub.Close()
	if err := emit(TurnEvent{Type: EventStarted}); err != nil {
		return err
	}
	n := &news{threadID: sess.ThreadID, turns: map[string]*newsTurn{}, forUser: func(taskID string) bool {
		t, err := s.d.Store.Task(ctx, taskID)
		return err == nil && !t.Origin.Owes()
	}}
	return followBus(ctx, sub, emit, func(ev events.Event) ([]TurnEvent, bool) { return n.handle(ev), false })
}

// news follows the turns of a thread that read task results.
type news struct {
	threadID string
	// forUser says whether the results of a task go to the user, and not to
	// a routine run, another bot or a Telegram chat.
	forUser func(taskID string) bool
	turns   map[string]*newsTurn // by turn id
}

type newsTurn struct {
	t     *tracker
	reply strings.Builder
}

func (n *news) handle(ev events.Event) []TurnEvent {
	if ev.Type == events.TypeItemCreated || ev.Type == events.TypeItemUpdated {
		var it domain.Item
		if json.Unmarshal(ev.Data, &it) != nil || it.ThreadID != n.threadID {
			return nil
		}
		if it.Kind == domain.KindTaskResults {
			turn := domain.Deref(it.TurnID)
			if turn == "" || n.turns[turn] != nil || it.Status == domain.ItemCancelled {
				return nil
			}
			var d domain.TaskResultsData
			if json.Unmarshal(it.Data, &d) != nil || len(d.TaskIDs) == 0 || !n.forUser(d.TaskIDs[0]) {
				return nil
			}
			t := newTracker(n.threadID, "")
			t.turnID = turn
			n.turns[turn] = &newsTurn{t: t}
			return nil
		}
	}
	for id, nt := range n.turns {
		for _, out := range nt.t.handle(ev) {
			switch out.Type {
			case EventDelta:
				nt.reply.WriteString(out.Text)
			case EventActivity:
				nt.reply.Reset() // words before a tool are a note to itself
			case EventDone:
				delete(n.turns, id)
				if text := strings.TrimSpace(nt.reply.String()); text != "" {
					return []TurnEvent{{Type: EventResult, Text: text}}
				}
			case EventError:
				delete(n.turns, id)
				return []TurnEvent{out}
			case EventCancelled:
				delete(n.turns, id)
			}
		}
	}
	return nil
}

// StopTask stops a task of a call.
func (s *Service) StopTask(id, turnID string) bool {
	sess, err := s.session(id)
	if err != nil {
		return false
	}
	return s.d.Engine.CancelCallTask(sess.BotID, turnID)
}

// Recall looks something up in the bot's memories and thread.
func (s *Service) Recall(ctx context.Context, id, query string) (string, error) {
	sess, err := s.session(id)
	if err != nil {
		return "", err
	}
	bot, err := s.d.Store.Bot(ctx, sess.BotID)
	if err != nil {
		return "", err
	}
	return s.d.Engine.CallRecall(ctx, bot, query), nil
}

// Remember saves a lasting fact the user told in a call.
func (s *Service) Remember(ctx context.Context, id, fact string) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(fact) == "" {
		return httpx.Invalid("There is nothing to remember.", "")
	}
	_, err = s.d.Engine.Memory.Save(ctx, sess.BotID, domain.MemoryCore, fact, domain.SourceBot)
	return err
}
