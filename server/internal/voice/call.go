package voice

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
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
		return &Error{400, "invalid_input", "A line needs a role and a text.", ""}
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
		return &Error{400, "invalid_input", "The task is empty.", ""}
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
	if err := emit(TurnEvent{Type: "started", Text: turnID, Ahead: ahead}); err != nil {
		return err
	}
	t := newTracker(sess.ThreadID, "")
	t.turnID = turnID
	return follow(ctx, sub, t, emit)
}

// News tells a call what the bot's background tasks brought: a task that was
// started in the call, or before it, can end while the user is on the line.
// It emits "started" once, then a "result" with the bot's words for each
// turn that read results, or an "error" when that turn failed. It runs until
// ctx ends.
func (s *Service) News(ctx context.Context, id, _ string, emit func(TurnEvent) error) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sub, _, _, _ := s.d.Bus.Subscribe(0, 4096)
	defer sub.Close()
	if err := emit(TurnEvent{Type: "started"}); err != nil {
		return err
	}
	n := &news{threadID: sess.ThreadID, turns: map[string]*newsTurn{}, forUser: func(taskID string) bool {
		t, err := s.d.Store.Task(ctx, taskID)
		return err == nil && !t.Origin.Owes()
	}}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-sub.C:
			if !ok {
				return &Error{500, "voice_events_lost", "The server fell behind while following the background tasks.", ""}
			}
			if out := n.handle(ev); out != nil {
				if err := emit(*out); err != nil {
					return err
				}
			}
		}
	}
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

func (n *news) handle(ev events.Event) *TurnEvent {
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
			case "delta":
				nt.reply.WriteString(out.Text)
			case "activity":
				nt.reply.Reset() // words before a tool are a note to itself
			case "done":
				delete(n.turns, id)
				if text := strings.TrimSpace(nt.reply.String()); text != "" {
					return &TurnEvent{Type: "result", Text: text}
				}
			case "error":
				delete(n.turns, id)
				return &TurnEvent{Type: "error", Text: out.Text}
			case "cancelled":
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
	if strings.TrimSpace(fact) == "" || s.d.Engine.Memory == nil {
		return &Error{400, "invalid_input", "There is nothing to remember.", ""}
	}
	_, err = s.d.Engine.Memory.Save(ctx, sess.BotID, domain.MemoryCore, fact, domain.SourceBot)
	return err
}
