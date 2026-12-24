package meetings

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Patch changes title, bot, notes or the planned time.
type Patch struct {
	Title *string `json:"title"`
	BotID *string `json:"botId"`
	Notes *struct {
		Markdown *string `json:"markdown"`
		Summary  *string `json:"summary"`
	} `json:"notes"`
	JoinAt *time.Time `json:"joinAt"`
}

// Edit takes a change of the user.
func (s *Service) Edit(ctx context.Context, id string, p Patch) (domain.Meeting, error) {
	if p.BotID != nil {
		if _, err := s.Store.Bot(ctx, *p.BotID); err != nil {
			return domain.Meeting{}, err
		}
	}
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if p.Title != nil {
			t := strings.TrimSpace(*p.Title)
			if t == "" {
				return fault(400, "invalid", "The title is empty.", "")
			}
			r.Title = domain.Truncate(t, 200)
		}
		if p.BotID != nil && *p.BotID != r.BotID {
			r.BotID = *p.BotID
		}
		if p.Notes != nil {
			if p.Notes.Markdown != nil {
				r.Notes.Markdown = domain.Truncate(*p.Notes.Markdown, 200_000)
			}
			if p.Notes.Summary != nil {
				r.Notes.Summary = domain.Truncate(strings.TrimSpace(*p.Notes.Summary), 4000)
			}
			at := s.Now()
			r.Notes.Edited, r.Notes.UpdatedAt = true, &at
			if r.Notes.State != domain.PartWriting {
				r.Notes.State, r.Notes.Problem = domain.PartReady, nil
			}
		}
		if p.JoinAt != nil {
			if r.State != domain.MeetingScheduled {
				return fault(409, "not_planned", "The bot is on its way already.", "")
			}
			at := p.JoinAt.UTC()
			r.JoinAt, r.EventID, r.Work.EventEnd = &at, "", nil // the user's time counts, not the calendar's
		}
		return nil
	})
	if err == nil && p.JoinAt != nil {
		s.watch(id)
	}
	return r.Meeting, err
}

// EditSegment puts a line right.
func (s *Service) EditSegment(ctx context.Context, id, segID string, text, speaker *string) (domain.MeetingSegment, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return domain.MeetingSegment{}, err
	}
	if text != nil && strings.TrimSpace(*text) == "" {
		return domain.MeetingSegment{}, fault(400, "invalid", "The line is empty.", "")
	}
	if speaker != nil && r.Speaker(*speaker) == nil {
		return domain.MeetingSegment{}, fault(400, "invalid", "This speaker is not in the meeting.", "")
	}
	g, rev, err := s.Store.EditSegment(ctx, id, segID, text, speaker)
	if err == nil {
		s.tellSegments(id, store.SegmentChange{Segments: []domain.MeetingSegment{g}, Rev: rev})
	}
	return g, err
}

// EditSpeaker names a speaker, makes two into one, or marks the user.
func (s *Service) EditSpeaker(ctx context.Context, id, speakerID string, name, mergeInto *string, isMe *bool) (domain.Meeting, error) {
	if mergeInto != nil && *mergeInto != "" {
		if *mergeInto == speakerID {
			return domain.Meeting{}, fault(400, "invalid", "A speaker cannot be put into itself.", "")
		}
		r, err := s.Store.Meeting(ctx, id)
		if err != nil {
			return r.Meeting, err
		}
		if r.Speaker(speakerID) == nil || r.Speaker(*mergeInto) == nil {
			return r.Meeting, fault(404, "not_found", "This speaker is not in the meeting.", "")
		}
		c, err := s.Store.MoveSegments(ctx, id, speakerID, *mergeInto)
		if err != nil {
			return r.Meeting, err
		}
		s.tellSegments(id, c)
		r, err = s.change(ctx, id, func(r *store.MeetingRecord) error {
			r.Speakers = slices.DeleteFunc(r.Speakers, func(x domain.MeetingSpeaker) bool { return x.ID == speakerID })
			return nil
		})
		return r.Meeting, err
	}
	known := ""
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		sp := r.Speaker(speakerID)
		if sp == nil {
			return fault(404, "not_found", "This speaker is not in the meeting.", "")
		}
		if name != nil {
			n := domain.Truncate(strings.TrimSpace(*name), 80)
			if n == "" {
				return fault(400, "invalid", "The name is empty.", "")
			}
			old := sp.Name
			sp.Name, sp.Named = n, true
			renameIn(&r.Notes, old, n)
		}
		if isMe != nil {
			for i := range r.Speakers {
				r.Speakers[i].IsMe = false
			}
			if sp.IsMe = *isMe; sp.IsMe {
				known = sp.Name
			}
		}
		return nil
	})
	if err == nil {
		s.addMeName(ctx, known) // the next call knows it by itself
	}
	return r.Meeting, err
}

// renameIn puts a new name into notes, when the old one was made up
// ("Speaker 2"): a real name could also be a part of other words.
func renameIn(n *domain.MeetingNotes, old, name string) {
	if !strings.HasPrefix(old, "Speaker ") || n.Edited {
		return
	}
	swap := func(t string) string { return replaceWhole(t, old, name) }
	n.Summary, n.Markdown = swap(n.Summary), swap(n.Markdown)
	for i := range n.Actions {
		n.Actions[i].Text, n.Actions[i].Owner = swap(n.Actions[i].Text), swap(n.Actions[i].Owner)
	}
}

// replaceWhole replaces "Speaker 1" but not the start of "Speaker 12".
func replaceWhole(t, old, name string) string {
	var b strings.Builder
	for {
		i := strings.Index(t, old)
		if i < 0 {
			return b.String() + t
		}
		end := i + len(old)
		b.WriteString(t[:i])
		if end < len(t) && t[end] >= '0' && t[end] <= '9' {
			b.WriteString(old)
		} else {
			b.WriteString(name)
		}
		t = t[end:]
	}
}

// ActionPatch changes an action.
type ActionPatch struct {
	Done  *bool   `json:"done"`
	Text  *string `json:"text"`
	Owner *string `json:"owner"`
	Due   *string `json:"due"`
}

func (p ActionPatch) put(a *domain.MeetingAction) error {
	if p.Text != nil {
		t := strings.TrimSpace(*p.Text)
		if t == "" {
			return fault(400, "invalid", "The action is empty.", "")
		}
		a.Text = domain.Truncate(t, 500)
	}
	if p.Owner != nil {
		a.Owner = domain.Truncate(strings.TrimSpace(*p.Owner), 80)
	}
	if p.Due != nil {
		a.Due = domain.Truncate(strings.TrimSpace(*p.Due), 80)
	}
	if p.Done != nil {
		a.Done = *p.Done
	}
	return nil
}

func (s *Service) actions(ctx context.Context, id string, fn func(n *domain.MeetingNotes) error) (domain.Meeting, error) {
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if err := fn(&r.Notes); err != nil {
			return err
		}
		at := s.Now()
		r.Notes.UpdatedAt = &at
		return nil
	})
	return r.Meeting, err
}

var noAction = fault(404, "not_found", "This action is not in the meeting any more.", "Open the meeting again.")

// EditAction changes an action.
func (s *Service) EditAction(ctx context.Context, id, actionID string, p ActionPatch) (domain.Meeting, error) {
	return s.actions(ctx, id, func(n *domain.MeetingNotes) error {
		for i := range n.Actions {
			if n.Actions[i].ID == actionID {
				return p.put(&n.Actions[i])
			}
		}
		return noAction
	})
}

// AddAction adds an action.
func (s *Service) AddAction(ctx context.Context, id string, p ActionPatch) (domain.Meeting, error) {
	return s.actions(ctx, id, func(n *domain.MeetingNotes) error {
		if p.Text == nil {
			return fault(400, "invalid", "The action is empty.", "")
		}
		if len(n.Actions) >= 200 {
			return fault(409, "too_many", "There are too many actions.", "")
		}
		a := domain.MeetingAction{ID: domain.NewID()}
		if err := p.put(&a); err != nil {
			return err
		}
		n.Actions = append(n.Actions, a)
		return nil
	})
}

// RemoveAction removes an action.
func (s *Service) RemoveAction(ctx context.Context, id, actionID string) (domain.Meeting, error) {
	return s.actions(ctx, id, func(n *domain.MeetingNotes) error {
		n.Actions = slices.DeleteFunc(n.Actions, func(a domain.MeetingAction) bool { return a.ID == actionID })
		return nil
	})
}

// GiveAction hands an action to a bot, as a message of the user in its chat.
// The user pressed the button, so the words count as theirs; where it came
// from is said too.
func (s *Service) GiveAction(ctx context.Context, id, actionID, botID string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	i := slices.IndexFunc(r.Notes.Actions, func(a domain.MeetingAction) bool { return a.ID == actionID })
	if i < 0 {
		return r.Meeting, noAction
	}
	a := r.Notes.Actions[i]
	if botID == "" {
		botID = r.BotID
	}
	text := "Please do this: " + a.Text
	if a.Due != "" {
		text += " (due: " + a.Due + ")"
	}
	text += fmt.Sprintf("\n\nIt comes from the call “%s” of %s.", r.Title, r.Begin().Format("2 January"))
	if s.Give == nil {
		return r.Meeting, fault(409, "not_possible", "No bot can take it now.", "")
	}
	if err := s.Give(ctx, botID, text); err != nil {
		return r.Meeting, err
	}
	return s.actions(ctx, id, func(n *domain.MeetingNotes) error {
		for i := range n.Actions {
			if n.Actions[i].ID == actionID {
				n.Actions[i].Given = true
			}
		}
		return nil
	})
}

// SaveNotes takes notes that a bot wrote with its tool.
type SaveNotes struct {
	Summary  *string           `json:"summary"`
	Markdown *string           `json:"markdown"`
	Title    *string           `json:"title"`
	Speakers map[string]string `json:"speakers"`
	Actions  []struct {
		Text  string `json:"text"`
		Owner string `json:"owner"`
		Due   string `json:"due"`
	} `json:"actions"`
}

func (s *Service) saveNotes(ctx context.Context, id string, in SaveNotes) (domain.Meeting, error) {
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		n := &r.Notes
		if in.Summary != nil {
			n.Summary = domain.Truncate(strings.TrimSpace(*in.Summary), 4000)
		}
		if in.Markdown != nil {
			n.Markdown = domain.Truncate(strings.TrimSpace(*in.Markdown), 200_000)
		}
		if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
			r.Title = domain.Truncate(strings.TrimSpace(*in.Title), 200)
		}
		for i := range r.Speakers {
			sp := &r.Speakers[i]
			if name := strings.TrimSpace(in.Speakers[sp.Name]); name != "" {
				old := sp.Name
				sp.Name, sp.Named = domain.Truncate(name, 80), true
				renameIn(n, old, sp.Name)
			}
		}
		if in.Actions != nil {
			old := n.Actions
			n.Actions = []domain.MeetingAction{}
			for _, a := range in.Actions {
				if t := strings.TrimSpace(a.Text); t != "" && len(n.Actions) < 200 {
					x := domain.MeetingAction{ID: domain.NewID(), Text: domain.Truncate(t, 500), Owner: domain.Truncate(a.Owner, 80), Due: domain.Truncate(a.Due, 80)}
					if i := slices.IndexFunc(old, func(o domain.MeetingAction) bool { return strings.EqualFold(o.Text, x.Text) }); i >= 0 {
						x.ID, x.Done, x.Given = old[i].ID, old[i].Done, old[i].Given
					}
					n.Actions = append(n.Actions, x)
				}
			}
		}
		at := s.Now()
		n.UpdatedAt, n.Edited = &at, true
		if n.State != domain.PartWriting {
			n.State, n.Problem = domain.PartReady, nil
		}
		return nil
	})
	return r.Meeting, err
}

// Get returns a meeting with everything the apps show.
func (s *Service) Get(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	return r.Meeting, err
}
