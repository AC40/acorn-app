package voice

import (
	"encoding/json"

	"acorn/internal/domain"
	"acorn/internal/events"
)

// TurnEvent is one line of the reply stream the voice worker reads.
type TurnEvent struct {
	// Type: "delta" (text to speak), "activity" (the bot started a tool;
	// Text is its title), "done" (the turn ended), "error" (the turn failed
	// without a reply; Text says why), "cancelled" (the message or the turn
	// was stopped), "approval" (the bot waits for the user's decision in the
	// app; Text is what it asks), "started" (a call task was accepted; Text is
	// its id, Ahead how many inputs run before it), "result" (News: Text is
	// what the bot says about background tasks that ended).
	Type  string `json:"type"`
	Text  string `json:"text,omitempty"`
	Ahead int    `json:"ahead,omitempty"`
	// Ask and ByVoice belong to "ask" and "ask_gone" (see WatchAsks).
	Ask     string `json:"ask,omitempty"`
	ByVoice bool   `json:"byVoice,omitempty"`
}

// tracker follows one voice message through the live events: the user
// message gets a turnId when its turn starts; the assistant messages of
// that turn are the reply; turn.completed ends it. It is the Go twin of
// the apps' VoiceTurnTracker.
type tracker struct {
	threadID string
	clientID string

	userItemID string
	turnID     string
	yielded    map[string]int // assistant item id → bytes sent
	tools      map[string]bool
	order      []string
	errText    string
	done       bool
}

func newTracker(threadID, clientID string) *tracker {
	return &tracker{threadID: threadID, clientID: clientID, yielded: map[string]int{}, tools: map[string]bool{}}
}

// handle turns one bus event into reply events (often none).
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
		return []TurnEvent{{Type: "delta", Text: d.TextDelta}}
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
			return []TurnEvent{{Type: "error", Text: t.errText}}
		}
		if c.Status == "cancelled" && len(t.order) == 0 {
			return []TurnEvent{{Type: "cancelled"}}
		}
		return []TurnEvent{{Type: "done"}}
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
			return []TurnEvent{{Type: "cancelled"}}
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
				out = append(out, TurnEvent{Type: "delta", Text: "\n\n"})
			}
			t.yielded[it.ID] = 0
			t.order = append(t.order, it.ID)
		}
		text := ""
		if it.Text != nil {
			text = *it.Text
		}
		if have := t.yielded[it.ID]; len(text) > have {
			out = append(out, TurnEvent{Type: "delta", Text: text[have:]})
			t.yielded[it.ID] = len(text)
		}
		return out
	case domain.KindToolCall:
		if t.tools[it.ID] {
			return nil // said once, when it started
		}
		t.tools[it.ID] = true
		var d struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(it.Data, &d)
		if d.Title == "" {
			return nil
		}
		return []TurnEvent{{Type: "activity", Text: d.Title}}
	case domain.KindApproval:
		if t.tools[it.ID] {
			return nil
		}
		t.tools[it.ID] = true
		var d struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(it.Data, &d)
		return []TurnEvent{{Type: "approval", Text: d.Title}}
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
