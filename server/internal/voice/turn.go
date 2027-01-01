package voice

import (
	"encoding/json"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/events"
)

type EventType string

const (
	EventDelta     EventType = "delta"
	EventActivity  EventType = "activity"
	EventDone      EventType = "done"
	EventError     EventType = "error"
	EventCancelled EventType = "cancelled"
	EventApproval  EventType = "approval"
	EventStarted   EventType = "started"
	EventResult    EventType = "result"
	EventAsk       EventType = "ask"
	EventAskGone   EventType = "ask_gone"
	EventRunning   EventType = "running"
)

type TurnEvent struct {
	Type       EventType `json:"type"`
	Text       string    `json:"text,omitempty"`
	Ahead      int       `json:"ahead,omitempty"`
	Ask        string    `json:"ask,omitempty"`
	ByVoice    bool      `json:"byVoice,omitempty"`
	Background bool      `json:"background,omitempty"`
}

type tracker struct {
	threadID string
	clientID string

	userItemID string
	turnID     string
	yielded    map[string]int
	tools      map[string]bool
	order      []string
	errText    string
	done       bool

	started   []string
	owesAnEnd func(taskID string) bool
}

func newTracker(threadID, clientID string) *tracker {
	return &tracker{threadID: threadID, clientID: clientID, yielded: map[string]int{}, tools: map[string]bool{}}
}

func (t *tracker) handle(ev events.Event) []TurnEvent {
	if t.done {
		return nil
	}
	switch ev.Type {
	case events.TypeItemCreated, events.TypeItemUpdated:
		var it domain.Item
		if json.Unmarshal(ev.Data, &it) != nil || it.ThreadID != t.threadID {
			return nil
		}
		return t.item(it)
	case events.TypeItemDelta:
		var d struct {
			ThreadID  string `json:"threadId"`
			ItemID    string `json:"itemId"`
			TextDelta string `json:"textDelta"`
		}
		if json.Unmarshal(ev.Data, &d) != nil || d.ThreadID != t.threadID {
			return nil
		}
		have, ok := t.yielded[d.ItemID]
		if !ok || d.TextDelta == "" {
			return nil
		}
		t.yielded[d.ItemID] = have + len(d.TextDelta)
		return []TurnEvent{{Type: EventDelta, Text: d.TextDelta}}
	case events.TypeTurnCompleted:
		var c struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Status   string `json:"status"`
		}
		if json.Unmarshal(ev.Data, &c) != nil || c.ThreadID != t.threadID || t.turnID == "" || c.TurnID != t.turnID {
			return nil
		}
		t.done = true
		if len(t.order) == 0 && t.errText != "" {
			return []TurnEvent{{Type: EventError, Text: t.errText}}
		}
		if c.Status == "cancelled" && len(t.order) == 0 {
			return []TurnEvent{{Type: EventCancelled}}
		}
		return []TurnEvent{{Type: EventDone, Background: t.owesAnEnd != nil && slices.ContainsFunc(t.started, t.owesAnEnd)}}
	}
	return nil
}

func (t *tracker) item(it domain.Item) []TurnEvent {
	if it.Kind == domain.KindUserMessage && t.isOurs(it) {
		t.userItemID = it.ID
		if it.TurnID != nil && *it.TurnID != "" {
			t.turnID = *it.TurnID
		}
		if it.Status == domain.ItemCancelled {
			t.done = true
			return []TurnEvent{{Type: EventCancelled}}
		}
		return nil
	}
	if t.turnID == "" || it.TurnID == nil || *it.TurnID != t.turnID {
		return nil
	}
	switch it.Kind {
	case domain.KindAssistantMessage:
		var out []TurnEvent
		if _, seen := t.yielded[it.ID]; !seen {
			if len(t.order) > 0 {
				out = append(out, TurnEvent{Type: EventDelta, Text: "\n\n"})
			}
			t.yielded[it.ID] = 0
			t.order = append(t.order, it.ID)
		}
		text := ""
		if it.Text != nil {
			text = *it.Text
		}
		if have := t.yielded[it.ID]; len(text) > have {
			out = append(out, TurnEvent{Type: EventDelta, Text: text[have:]})
			t.yielded[it.ID] = len(text)
		}
		return out
	case domain.KindToolCall:
		if t.tools[it.ID] {
			return nil
		}
		t.tools[it.ID] = true
		var d struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(it.Data, &d)
		if d.Title == "" {
			return nil
		}
		return []TurnEvent{{Type: EventActivity, Text: d.Title}}
	case domain.KindApproval:
		if t.tools[it.ID] {
			return nil
		}
		t.tools[it.ID] = true
		var d struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(it.Data, &d)
		return []TurnEvent{{Type: EventApproval, Text: d.Title}}
	case domain.KindTasks:
		var d domain.TasksData
		_ = json.Unmarshal(it.Data, &d)
		t.started = append(t.started, d.TaskIDs...)
	case domain.KindError:
		if it.Text != nil {
			t.errText = *it.Text
		}
	}
	return nil
}

func (t *tracker) isOurs(it domain.Item) bool {
	if t.userItemID != "" && it.ID == t.userItemID {
		return true
	}
	var d struct {
		ClientID *string `json:"clientId"`
	}
	_ = json.Unmarshal(it.Data, &d)
	return d.ClientID != nil && *d.ClientID == t.clientID
}
