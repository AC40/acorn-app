package meetings

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

type Patch struct {
	Title *string `json:"title"`
	BotID *string `json:"botId"`
	Notes *struct {
		Markdown *string `json:"markdown"`
		Summary  *string `json:"summary"`
	} `json:"notes"`
	JoinAt   *time.Time `json:"joinAt"`
	Language *string    `json:"language"`
}

func (s *Service) Edit(ctx context.Context, id string, p Patch) (domain.Meeting, error) {
	if p.BotID != nil {
		if err := s.knownBot(ctx, *p.BotID); err != nil {
			return domain.Meeting{}, err
		}
	}
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if p.Title != nil {
			t := strings.TrimSpace(*p.Title)
			if t == "" {
				return httpx.Invalid("The title is empty.", "")
			}
			r.Title, r.Work.AutoTitle = domain.Truncate(t, 200), false
		}
		if p.BotID != nil {
			r.BotID = *p.BotID
		}
		if p.Notes != nil {
			setTexts(&r.Notes, p.Notes.Summary, p.Notes.Markdown)
			at := s.Now()
			r.Notes.Edited, r.Notes.UpdatedAt = true, &at
			if r.Notes.State != domain.PartWriting {
				r.Notes.State, r.Notes.Problem = domain.PartReady, nil
			}
		}
		if p.Language != nil {
			l := language2(*p.Language)
			if l != "" && !knownLanguage(l) {
				return httpx.Invalid("This language is not known.", "Send its short code, such as de.")
			}
			r.Work.Language = &l
		}
		if p.JoinAt != nil {
			if r.State != domain.MeetingScheduled {
				return httpx.Err(409, "not_planned", "The bot is on its way already.", "")
			}
			at := p.JoinAt.UTC()
			r.JoinAt, r.EventID, r.Work.EventEnd = &at, "", nil
		}
		return nil
	})
	if err == nil && p.JoinAt != nil {
		s.watch(id)
	}
	return r.Meeting, err
}

func (s *Service) EditSegment(ctx context.Context, id, segID string, text, speaker *string) (domain.MeetingSegment, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return domain.MeetingSegment{}, err
	}
	if text != nil && strings.TrimSpace(*text) == "" {
		return domain.MeetingSegment{}, httpx.Invalid("The line is empty.", "")
	}
	if speaker != nil && r.Speaker(*speaker) == nil {
		return domain.MeetingSegment{}, httpx.Invalid("This speaker is not in the meeting.", "")
	}
	g, rev, err := s.Store.EditSegment(ctx, id, segID, text, speaker)
	if errors.Is(err, store.ErrNotFound) {
		return g, httpx.Err(404, "line_not_found", "This line is not in the transcript any more.", "Open the meeting again.")
	}
	if err == nil {
		s.tellSegments(id, store.SegmentChange{Segments: []domain.MeetingSegment{g}, Rev: rev})
	}
	return g, err
}

var noSpeaker = httpx.Err(404, "not_found", "This speaker is not in the meeting.", "")

func (s *Service) MergeSpeakers(ctx context.Context, id, from, into string) (domain.Meeting, error) {
	if from == into {
		return domain.Meeting{}, httpx.Invalid("A speaker cannot be put into itself.", "")
	}
	var c store.SegmentChange
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) (err error) {
		if r.Speaker(from) == nil || r.Speaker(into) == nil {
			return noSpeaker
		}
		merge(r, from, into)
		c, err = s.Store.MoveSegments(ctx, id, from, into)
		return err
	})
	s.tellSegments(id, c)
	return r.Meeting, err
}

func (s *Service) EditSpeaker(ctx context.Context, id, speakerID string, name *string, isMe *bool) (domain.Meeting, error) {
	me := ""
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		sp := r.Speaker(speakerID)
		if sp == nil {
			return noSpeaker
		}
		if name != nil {
			n := cleanName(*name)
			if n == "" {
				return httpx.Invalid("The name is empty.", "")
			}
			nameSpeaker(r, sp, n)
		}
		if isMe != nil {
			for i := range r.Speakers {
				r.Speakers[i].IsMe = false
			}
			if sp.IsMe = *isMe; sp.IsMe {
				me = sp.Name
			}
		}
		return nil
	})
	if err == nil {
		s.addMeName(ctx, me)
	}
	return r.Meeting, err
}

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
			return httpx.Invalid("The action is empty.", "")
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

var noAction = httpx.Err(404, "not_found", "This action is not in the meeting any more.", "Open the meeting again.")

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

func (s *Service) AddAction(ctx context.Context, id string, p ActionPatch) (domain.Meeting, error) {
	return s.actions(ctx, id, func(n *domain.MeetingNotes) error {
		if p.Text == nil {
			return httpx.Invalid("The action is empty.", "")
		}
		if len(n.Actions) >= mostActions {
			return httpx.Err(409, "too_many", "There are too many actions.", "")
		}
		a := domain.MeetingAction{ID: domain.NewID()}
		if err := p.put(&a); err != nil {
			return err
		}
		n.Actions = append(n.Actions, a)
		return nil
	})
}

func (s *Service) RemoveAction(ctx context.Context, id, actionID string) (domain.Meeting, error) {
	return s.actions(ctx, id, func(n *domain.MeetingNotes) error {
		n.Actions = slices.DeleteFunc(n.Actions, func(a domain.MeetingAction) bool { return a.ID == actionID })
		return nil
	})
}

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

type SaveNotes struct {
	Summary  *string           `json:"summary"`
	Markdown *string           `json:"markdown"`
	Title    *string           `json:"title"`
	Speakers map[string]string `json:"speakers"`
	Actions  []draftAction     `json:"actions"`
}

type unknownSpeakers []string

func (u unknownSpeakers) Error() string {
	return "Nothing was saved. These speakers are not in the call:\n" + strings.Join(u, "\n")
}

func namesOf(m domain.Meeting) (names []string) {
	for _, sp := range m.Speakers {
		names = append(names, speakerName(m, sp.ID))
	}
	return names
}

func checkRenames(m domain.Meeting, renames map[string]string) error {
	names := namesOf(m)
	var unknown unknownSpeakers
	for _, old := range slices.Sorted(maps.Keys(renames)) {
		if !slices.Contains(names, old) {
			unknown = append(unknown, old)
		}
	}
	if len(unknown) > 0 {
		return unknown
	}
	for _, old := range names {
		if name, ok := renames[old]; ok && cleanName(name) == "" {
			return httpx.Invalid("Nothing was saved. The new name for this speaker is empty: "+old, "")
		}
	}
	return nil
}

func (s *Service) saveNotes(ctx context.Context, id string, in SaveNotes) (domain.Meeting, error) {
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if err := checkRenames(r.Meeting, in.Speakers); err != nil {
			return err
		}
		n := &r.Notes
		setTexts(n, in.Summary, in.Markdown)
		if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
			r.Title, r.Work.AutoTitle = domain.Truncate(strings.TrimSpace(*in.Title), 200), false
		}
		if in.Actions != nil {
			n.Actions = mergeActions(n.Actions, in.Actions)
		}
		for i := range r.Speakers {
			sp := &r.Speakers[i]
			if name := cleanName(in.Speakers[speakerName(r.Meeting, sp.ID)]); name != "" {
				nameSpeaker(r, sp, name)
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

func (s *Service) Get(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	return r.Meeting, err
}
