package voice

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
)

type Line struct {
	Role        string `json:"role"`
	Text        string `json:"text"`
	Interrupted bool   `json:"interrupted"`
}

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
	t.owesAnEnd = func(taskID string) bool {
		x, err := s.d.Store.Task(ctx, taskID)
		return err == nil && !(x.Ended() && x.DeliveredAt != nil)
	}
	return t.follow(ctx, sub, emit)
}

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
	running := s.d.Engine.OpenTasks(ctx, sess.BotID)
	if err := emit(TurnEvent{Type: EventRunning, Text: running}); err != nil {
		return err
	}
	n := &news{threadID: sess.ThreadID, turns: map[string]*newsTurn{}, forUser: func(taskID string) bool {
		t, err := s.d.Store.Task(ctx, taskID)
		return err == nil && !t.Origin.Owes()
	}}
	return followBus(ctx, sub, emit, func(ev events.Event) ([]TurnEvent, bool) {
		if ev.Type != events.TypeTaskUpdated && ev.Type != events.TypeTaskDeleted {
			return n.handle(ev), false
		}
		before := running
		if running = s.d.Engine.OpenTasks(ctx, sess.BotID); running == before {
			return nil, false
		}
		return []TurnEvent{{Type: EventRunning, Text: running}}, false
	})
}

type news struct {
	threadID string
	forUser  func(taskID string) bool
	turns    map[string]*newsTurn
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
				nt.reply.Reset()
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

func (s *Service) StopTask(id, turnID string) bool {
	sess, err := s.session(id)
	if err != nil {
		return false
	}
	return s.d.Engine.CancelCallTask(sess.BotID, turnID)
}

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

func (s *Service) Remember(ctx context.Context, id, fact string) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(fact) == "" {
		return httpx.Invalid("There is nothing to remember.", "")
	}
	_, err = s.d.Engine.Memory.Remember(ctx, sess.BotID, fact)
	return err
}
