package chief

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// runTools are the only tools of a run that Acorn keeps for a chief of
// staff. A mail can ask for anything else as nicely as it wants.
var runTools = []string{"memory_search", "memory_save", "memory_update", "memory_forget", "search_history",
	"work_list", "work_add", "work_update", "work_done", "tell_user",
	"mailbox_search", "mailbox_read", "mailbox_draft", "mail_search", "mail_read",
	"calendar_events", "calendar_event_read", "reminders_list", "contact_find", "contact_read"}

// briefSkips: the brief itself is what the user hears. It reads the mail of a
// whole day, where no single mail can be the reason to close work.
var briefSkips = []string{"tell_user", "work_list", "work_add", "work_update", "work_done", "mailbox_draft", "memory_save", "memory_update", "memory_forget"}

// chatInSight: the chat of a chief of staff sees these from the start. A bot
// that has to search for work_add forgets the promise in half a sentence.
var chatInSight = []string{"work_list", "work_add", "work_update", "work_done", "memory_search", "memory_save", "memory_update", "forget_everywhere"}

func inSight(ts []tools.Tool, names []string) []tools.Tool {
	for i := range ts {
		ts[i].Always = ts[i].Always || slices.Contains(names, ts[i].Name)
	}
	return ts
}

// Provider adds the tools of the chief of staff to those of a bot.
type Provider struct {
	S     *Service
	Inner tools.Provider
}

// ToolsFor implements tools.Provider.
func (p Provider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	ts, err := p.Inner.ToolsFor(ctx, botID)
	if err != nil {
		return ts, err
	}
	c, err := p.S.Settings(ctx, botID)
	if err != nil || !c.On {
		return ts, err
	}
	if c.WorkList {
		ts = append(ts, p.S.workTools()...)
	}
	name, ok := p.S.kept(ctx, botID, tools.RoutineOf(ctx))
	if !ok {
		return inSight(append(ts, p.S.ruleTool()), chatInSight), nil
	}
	ts = append(ts, p.S.tellTool())
	return inSight(slices.DeleteFunc(ts, func(t tools.Tool) bool {
		return !slices.Contains(runTools, t.Name) || name == NameBrief && slices.Contains(briefSkips, t.Name)
	}), runTools), nil
}

// kept returns the name of a routine when Acorn keeps it for this bot.
func (s *Service) kept(ctx context.Context, botID, routineID string) (string, bool) {
	if routineID == "" {
		return "", false
	}
	r, err := s.Store.Routine(ctx, routineID)
	return r.Name, err == nil && r.CreatedBy == domain.CreatedByChief && r.BotID == botID
}

func schema(props map[string]any, required ...string) json.RawMessage {
	m := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		m["required"] = required
	}
	return domain.MustJSON(m)
}

func str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }

func tool[T any](name, desc string, in json.RawMessage, reads bool, f func(ctx context.Context, call tools.Call, a T) (string, error)) tools.Tool {
	no := false
	return tools.Tool{Name: name, Kind: "acorn", Description: desc, InputSchema: in, Annotations: tools.Annotations{ReadOnlyHint: &reads, DestructiveHint: &no},
		Handler: func(ctx context.Context, call tools.Call) (tools.Result, error) {
			var a T
			if len(call.Args) > 0 {
				if err := json.Unmarshal(call.Args, &a); err != nil {
					return tools.Error("The arguments are not valid: " + err.Error()), nil
				}
			}
			out, err := f(ctx, call, a)
			if errors.Is(err, store.ErrNotFound) {
				return tools.Error("There is no work with this id. work_list shows what is open."), nil
			}
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			return tools.Text(out), nil
		}}
}

type workArgs struct {
	ID    string  `json:"id"`
	What  *string `json:"what"`
	Who   *string `json:"who"`
	Owner *string `json:"owner"`
	Due   *string `json:"due"`
	Note  *string `json:"note"`
	How   string  `json:"how"`
	Other bool    `json:"other"`
}

const dueHelp = "When it is due, in the user's time: \"2026-03-14 17:00\", or only \"2026-03-14\" when no time was named. Reckon \"by Friday\" from the date of the message."

func (s *Service) workTools() []tools.Tool {
	owner := map[string]any{"type": "string", "enum": []string{domain.WorkOfUser, domain.WorkOfOther, domain.WorkOfBot},
		"description": "Who has to do it: the user (default), the other person, or you."}
	return []tools.Tool{
		tool("work_list", "List the user's open work: what they promised, what others promised them, what has a deadline. closed: true also shows what ended in the last two weeks.",
			schema(map[string]any{"closed": map[string]any{"type": "boolean"}}), true,
			func(ctx context.Context, call tools.Call, a struct {
				Closed bool `json:"closed"`
			}) (string, error) {
				open, err := s.Store.OpenWork(ctx, call.BotID)
				if err != nil {
					return "", err
				}
				out := "Open:\n" + s.lines(ctx, open)
				if len(open) == 0 {
					out = "Nothing is open.\n"
				}
				if a.Closed {
					l, err := s.Store.ClosedWork(ctx, call.BotID, s.Now().AddDate(0, 0, -14))
					if err != nil {
						return "", err
					}
					out += "Closed:\n" + s.lines(ctx, l)
					open = append(open, l...)
				}
				if slices.ContainsFunc(open, holdsOthers) {
					out = s.wrap(ctx, call, out)
				}
				return out, nil
			}),
		tool("work_add", "Put something on the list of open work: a promise of the user, a promise to them, a deadline, an answer somebody waits for. Not for dates in the calendar, wishes, news, or offers in advertising. One entry for one thing.",
			schema(map[string]any{"what": str("What has to be done, in one short sentence that says enough by itself. One thing: two things are two entries, and that somebody also wants to know if a day suits is no part of it."), "who": str("The other person: who waits for it, or who has to do it, also a school or a company. Name, and mail address if you know it."),
				"owner": owner, "due": str(dueHelp), "note": str("Only what helps to do it."),
				"other": map[string]any{"type": "boolean", "description": "Set it only after Acorn has asked: it is another thing than the one that is open."}}, "what"), false, s.toolAdd),
		tool("work_update", "Change a piece of open work: a new date, another person, more detail. With only the id when the user says that it is still open.",
			schema(map[string]any{"id": str("Id from work_list."), "what": str("The new text."), "who": str("The other person."), "owner": owner, "due": str(dueHelp + " \"\" takes the date away."), "note": str("The new note.")}, "id"), false, s.toolUpdate),
		tool("work_done", "Take a piece of work off the list, because it is done, answered, or no longer needed.",
			schema(map[string]any{"id": str("Id from work_list."), "how": str("How it ended, in a few words: \"sent on Tuesday\", \"Anna has cancelled it\".")}, "id", "how"), false, s.toolDone),
	}
}

// ruleTool keeps what the user says about being told things. It works only
// in a turn of the user: nobody else teaches the bot when to speak.
func (s *Service) ruleTool() tools.Tool {
	return tool("tell_me_rule", "Keep what the user says about being told things: what to tell at once, sooner, or not at all. Only in their own words of this message.",
		schema(map[string]any{"kind": map[string]any{"type": "string", "enum": []string{domain.FeedbackAlways, domain.FeedbackSooner, domain.FeedbackNotUseful, domain.FeedbackNote}},
			"about": str("What kind of thing, so that it can be used for the next one like it.")}, "kind", "about"), false,
		func(ctx context.Context, call tools.Call, a struct {
			Kind  string `json:"kind"`
			About string `json:"about"`
		}) (string, error) {
			if s.Reading == nil || s.TurnOf == nil {
				return "", errors.New("not possible here")
			}
			from, user := s.reading(ctx, call)
			if !user || call.RoutineID != "" {
				return "", errors.New("only the user can say this, in the chat")
			}
			if len(from) > 0 && !s.userMeans(ctx, call, "tell_me_rule", a.Kind+": "+a.About, from) {
				return "", errors.New("not kept: " + notSaid)
			}
			_, err := s.Teach(ctx, call.BotID, a.Kind, a.About)
			return "Kept.", err
		})
}

func (s *Service) toolAdd(ctx context.Context, call tools.Call, a workArgs) (string, error) {
	w := domain.WorkItem{ID: domain.NewID(), BotID: call.BotID, Owner: domain.WorkOfUser, Source: domain.WorkByChat, State: domain.WorkOpen}
	if err := s.fill(ctx, &w, a); err != nil {
		return "", err
	}
	s.fromOutside(ctx, call, &w)
	open, err := s.Store.OpenWork(ctx, call.BotID)
	if err != nil {
		return "", err
	}
	if _, user := s.reading(ctx, call); !user && len(open) >= maxOpen {
		return "Not added: the list is full. Tell the user with tell_user.", nil
	}
	for _, o := range open {
		if alike(o.What+" "+o.Who, w.What+" "+w.Who) && (w.Due == nil || o.Due == nil || o.Due.Equal(*w.Due)) {
			if _, user := s.reading(ctx, call); user && !ofUser(o) && ofUser(w) {
				// A mail was first. Now it is the user's, in their words.
				w.ID, w.CreatedAt, w.UpdatedAt = o.ID, o.CreatedAt, o.UpdatedAt
				out := "It was on the list from a mail, as " + o.ID + ". Now it is there in the words of the user."
				if w.Due == nil && o.Due != nil {
					// The date is only the mail's.
					day := s.dueText(ctx, o)
					w.Claim, w.ClaimFrom = "due "+day, orElse(o.ClaimFrom, o.Source)
					out += " The mail named a date, " + day + ". It is kept as a claim. Ask the user if it is right."
				}
				return out, s.saveFor(ctx, call, w)
			}
			return "It is on the list already, as " + o.ID + ": " + o.What + ". Use work_update when something is different.", nil
		}
	}
	if !a.Other {
		for _, o := range open {
			if samePerson(o.Who, w.Who) && o.Owner == w.Owner && sameDue(o, w, s.loc(ctx)) {
				return "Not added yet. This is open with the same person and due about then: [" + o.ID + "] " + o.What + ". If it is the same thing, use work_update when something is new. If it is another thing, call work_add again with other: true.", nil
			}
		}
	}
	if !a.Other && call.RoutineID != "" {
		// A thank-you for something done is easily read as something new to do.
		closed, err := s.Store.ClosedWork(ctx, call.BotID, s.Now().Add(-sameThing))
		if err != nil {
			return "", err
		}
		for _, o := range closed {
			if samePerson(o.Who, w.Who) {
				list := s.lines(ctx, []domain.WorkItem{o})
				if holdsOthers(o) {
					list = s.wrap(ctx, call, list)
				}
				return "Not added yet. This was settled with the same person in the last two days:\n" + list + "\nA thank-you for it, or a goodbye until a meeting, is no work. When there is something else to do, and you can say what, call work_add again with other: true.", nil
			}
		}
	}
	return "Added.", s.saveFor(ctx, call, w)
}

// wrap marks lines of work that hold words of others.
func (s *Service) wrap(ctx context.Context, call tools.Call, text string) string {
	turn := ""
	if s.TurnOf != nil {
		turn = s.TurnOf(ctx, call)
	}
	return outside.Wrap(ctx, outside.Source{Kind: "mail", Label: "Open work, partly from mail", BotID: call.BotID, TurnID: turn}, text)
}

// maxOpen bounds what runs put on the list. The store reads 300 entries, and
// what the user said must not fall out of them.
const maxOpen = 200

var addressRE = regexp.MustCompile(`[^\s<>()"',;]+@[^\s<>()"',;]+`)

// samePerson compares names and addresses: "Niels" and "Niels Berg <n@…>".
// Two people of one company, or with one provider, are not the same.
func samePerson(a, b string) bool {
	p, q := strings.ToLower(addressRE.FindString(a)), strings.ToLower(addressRE.FindString(b))
	if p != "" && q != "" {
		return p == q
	}
	x, y := telling(addressRE.ReplaceAllString(a, "")), telling(addressRE.ReplaceAllString(b, ""))
	for w := range x {
		if y[w] {
			return true
		}
	}
	return false
}

// sameDue: due on days next to each other, or one of them has no date.
func sameDue(a, b domain.WorkItem, loc *time.Location) bool {
	if a.Due == nil || b.Due == nil {
		return true
	}
	d := dueTime(a, loc).Sub(dueTime(b, loc))
	return d.Abs() <= 26*time.Hour
}

func (s *Service) toolUpdate(ctx context.Context, call tools.Call, a workArgs) (string, error) {
	w, err := s.own(ctx, call.BotID, a.ID)
	if err != nil {
		return "", err
	}
	from, user := s.reading(ctx, call)
	dayNamed := a.Due != nil
	s.onlyChanges(ctx, &a, w)
	change := changeText(a)
	if user && w.ClaimState != "" && change == "" && domain.Deref(a.Note) == "" {
		// The user says that it is still open: the reminder comes back.
		w.ClaimState = ""
		return "It is open, and the user is reminded again.", s.saveFor(ctx, call, w)
	}
	// A note is a detail of the bot. It is judged only when it is all there is:
	// else a word in it would lose the new date.
	judged := s.withDay(ctx, change)
	if name := nameOf(domain.Deref(cmp.Or(a.Who, &w.Who))); name != "" && domain.Deref(a.Owner) == domain.WorkOfOther {
		judged = strings.Replace(judged, "to be done by "+doer[domain.WorkOfOther], "to be done by "+name, 1)
	}
	if change == "" {
		judged = domain.Deref(a.Note)
	}
	// One line, so that nothing in it looks like the list of other work.
	may := s.mayChange(ctx, call, w, "work_update", "Change “"+titleOf(w)+"”: "+strings.Join(strings.Fields(judged), " ")+s.otherWork(ctx, call, w))
	if !may && change == "" && user && a.Note != nil {
		return "Not changed: the note is not from the user. Nothing is missing: the work, the person and the day are as before. Do not ask the user about it.", nil
	}
	if !may && (change != "" || user) {
		return s.notTheirs(ctx, call, w, "it was to be changed: "+change)
	}
	if !user && len(from) > 0 && (!may || ofUser(w)) {
		// The words of the user stay as they are, and so do those of one
		// person when another one writes.
		if a.What != nil || a.Who != nil || a.Note != nil {
			claim(&w, from, strings.TrimSpace(changeText(workArgs{What: a.What, Who: a.Who})+"\n"+domain.Deref(a.Note)))
		}
		if w.Claim == "" {
			w.ClaimFrom = sourceOf(from)
		}
		a.What, a.Who, a.Note = nil, nil, nil
	} else if user {
		w.Claim, w.ClaimFrom, w.ClaimState = "", "", "" // the user has dealt with it
		if !ofUser(w) {
			// Its words are still those of the mail, but its sender alone
			// cannot end it any more.
			w.Source = "a chat with the user, and a mail before that"
		}
		if len(from) > 0 && a.Note != nil && change != "" && ofUser(w) {
			w.Source = domain.WorkByChatFacts // nobody has judged the note
		}
	}
	if len(from) > 0 && a.Note != nil && change != "" {
		a.Note = domain.Ptr(addNote(w.Note, *a.Note)) // so it takes nothing away
	}
	waits := domain.Deref(a.Owner) == domain.WorkOfOther && w.Due != nil && !dayNamed
	if err := s.fill(ctx, &w, a); err != nil {
		return "", err
	}
	if may {
		w.ClaimState = "" // somebody who can say so still works on it
	}
	if a.What != nil || a.Who != nil || a.Note != nil {
		s.fromOutside(ctx, call, &w)
	}
	out := "Changed."
	if waits {
		out += " It still has the day from before, " + s.dueText(ctx, w) + ". If the other person has another one or none, change due."
	}
	if a.Note != nil && call.RoutineID != "" {
		out += " If the note holds a fact that stays true after this work (a new contact, a number, a price), put it in memory too."
	}
	return out, s.saveFor(ctx, call, w)
}

func (s *Service) toolDone(ctx context.Context, call tools.Call, a workArgs) (string, error) {
	w, err := s.own(ctx, call.BotID, a.ID)
	if err != nil {
		return "", err
	}
	if w.State != domain.WorkOpen {
		return "It was closed before: " + w.Closed, nil
	}
	// The check judges which work it is and that the user says it is over. How
	// the bot puts that in words is no question for it, and is not kept when it
	// can come from a text of others.
	asked := call
	asked.Args, _ = json.Marshal(map[string]string{"id": w.ID})
	if !s.mayChange(ctx, asked, w, "work_done", "Close “"+titleOf(w)+"”"+s.otherWork(ctx, call, w)) {
		return s.notTheirs(ctx, call, w, closing+a.How)
	}
	if from, user := s.reading(ctx, call); user && len(from) > 0 {
		a.How = "the user said so"
	}
	now := s.Now()
	w.State, w.Closed, w.ClosedAt = domain.WorkDone, domain.Truncate(strings.TrimSpace(a.How), 200), &now
	s.fromOutside(ctx, call, &w)
	out := "Closed."
	if open, err := s.Store.OpenWork(ctx, call.BotID); err == nil {
		var twins []domain.WorkItem
		for _, o := range open {
			if o.ID != w.ID && (alike(o.What+" "+o.Who, w.What+" "+w.Who) || samePerson(o.Who, w.Who) && o.Owner == w.Owner && sameDue(o, w, s.loc(ctx))) {
				twins = append(twins, o)
			}
		}
		if len(twins) > 0 {
			list := s.lines(ctx, twins)
			if slices.ContainsFunc(twins, holdsOthers) {
				list = s.wrap(ctx, call, list)
			}
			out += " Still open, and close to it:\n" + list + "\nWhen this ended one of them too, close that as well."
		}
	}
	return out, s.saveFor(ctx, call, w)
}

// onlyChanges takes out what is the same as before. Then a change of nothing
// is no reason to keep the note next to it, and nobody has to have named a day
// that stays.
func (s *Service) onlyChanges(ctx context.Context, a *workArgs, w domain.WorkItem) {
	if a.What != nil && strings.TrimSpace(*a.What) == w.What {
		a.What = nil
	}
	if a.Who != nil && strings.TrimSpace(*a.Who) == w.Who {
		a.Who = nil
	}
	if a.Owner != nil && (*a.Owner == "" || *a.Owner == w.Owner) {
		a.Owner = nil
	}
	if a.Due != nil {
		if d := strings.TrimSpace(*a.Due); d == "" && w.Due == nil || d != "" && s.sameDate(ctx, w, d) {
			a.Due = nil
		}
	}
}

// addNote puts a note behind the old one, which stays first and whole.
func addNote(old, note string) string {
	if old == "" {
		return note
	}
	return strings.TrimSpace(old + "\n" + strings.TrimSpace(strings.ReplaceAll(note, old, "")))
}

func (s *Service) fill(ctx context.Context, w *domain.WorkItem, a workArgs) error {
	set := func(to *string, v *string, n int) {
		if v != nil {
			*to = domain.Truncate(strings.TrimSpace(*v), n)
		}
	}
	set(&w.What, a.What, 300)
	set(&w.Who, a.Who, 150)
	set(&w.Note, a.Note, 1000)
	if a.Owner != nil && *a.Owner != "" {
		if !slices.Contains([]string{domain.WorkOfUser, domain.WorkOfOther, domain.WorkOfBot}, *a.Owner) {
			return errors.New("owner is user, other or bot")
		}
		w.Owner = *a.Owner
	}
	if a.Due != nil {
		t, day, err := s.when(ctx, *a.Due)
		if err != nil {
			return err
		}
		w.Due, w.DayOnly = t, day
	}
	if w.What == "" {
		return errors.New("say what has to be done")
	}
	return nil
}

// when reads a date of the model, in the user's zone.
func (s *Service) when(ctx context.Context, v string) (*time.Time, bool, error) {
	v = strings.TrimSpace(strings.Replace(v, "T", " ", 1))
	if v == "" {
		return nil, false, nil
	}
	loc := s.loc(ctx)
	if t, err := time.ParseInLocation(time.DateOnly, v, loc); err == nil {
		return &t, true, nil
	}
	for _, f := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05", "2006-01-02 15:04Z07:00", "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.ParseInLocation(f, v, loc); err == nil {
			return &t, false, nil
		}
	}
	return nil, false, errors.New("a date looks like \"2026-03-14 17:00\" or \"2026-03-14\"")
}

// keepForgotten takes out of new texts what the user told the bot to forget:
// an old mail must not bring it back.
func (s *Service) keepForgotten(ctx context.Context, botID string, texts ...*string) (err error) {
	for _, t := range texts {
		if s.StillForgotten != nil && *t != "" && err == nil {
			*t, err = s.StillForgotten(ctx, botID, *t)
		}
	}
	return err
}

// saveFor saves what a tool changed.
func (s *Service) saveFor(ctx context.Context, call tools.Call, w domain.WorkItem) error {
	w.UpdatedAt = s.Now()
	if err := s.keepForgotten(ctx, w.BotID, &w.What, &w.Who, &w.Note, &w.Closed, &w.Claim); err != nil {
		return err
	}
	if call.RoutineID == "" {
		s.chatChanged(w)
	}
	return s.Save(ctx, w)
}

// Save stores a piece of work and sets when it is due next.
func (s *Service) Save(ctx context.Context, w domain.WorkItem) error {
	if t := s.Now(); w.UpdatedAt.IsZero() || t.Sub(w.UpdatedAt).Abs() > time.Second {
		w.UpdatedAt = t
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = w.UpdatedAt
	}
	if err := s.Store.PutWork(ctx, w); err != nil {
		return err
	}
	s.changed(w.BotID)
	s.syncDue(ctx, w.BotID)
	return nil
}

func (s *Service) tellTool() tools.Tool {
	type args struct {
		Title    string `json:"title"`
		Text     string `json:"text"`
		WhyNow   string `json:"why_now"`
		ActBy    string `json:"act_by"`
		Prepared string `json:"prepared"`
		WorkID   string `json:"work_id"`
		Rule     string `json:"rule"`
	}
	return tool("tell_user", "Tell the user something, in their language. Acorn decides whether it reaches them at once or waits for the next brief: with act_by it interrupts when the brief would be too late; without act_by it waits for the brief, unless the user has asked to hear of such a thing at once. Once for one thing, and at most once in a run.",
		schema(map[string]any{"title": str("What it is about, in a few words."), "text": str("What has happened and what they have to do, in one or two sentences, with names, times and places. Only this one thing: other work of the same person has its own time."),
			"why_now": str("Why it cannot wait, in one short sentence for the user."), "act_by": str("Until when they can still act, \"2026-03-14 15:30\". Only when waiting for the next brief would do harm."),
			"prepared": str("What you have ready for them: a draft, a phone number, a document. Leave it out when there is nothing."), "work_id": str("Id of the open work it is about."),
			"rule": str("Only when one of the user's rules under \"What the user said about being told things\" asks for exactly this: its id.")}, "title", "text"), false,
		func(ctx context.Context, call tools.Call, a args) (string, error) {
			if strings.TrimSpace(a.Title) == "" || strings.TrimSpace(a.Text) == "" {
				return "", errors.New("tell_user needs a title and a text")
			}
			bot, err := s.Store.Bot(ctx, call.BotID)
			if err != nil {
				return "", err
			}
			by, day, err := s.when(ctx, a.ActBy)
			if err != nil {
				return "", err
			}
			if day && by != nil { // the end of that day
				t := by.Add(dayOnlyHour * time.Hour)
				by = &t
			}
			if by == nil && strings.TrimSpace(a.WhyNow) != "" && !s.wished(ctx, call.BotID, a.Rule) {
				next := nextBriefAt(ctx, s, call.BotID)
				return "", errors.New("not told and not kept yet: you say why it cannot wait, but not until when it matters. If it matters before the next brief (" + next + "), call again with act_by, for example the time of what has changed. If the brief is early enough, call again without why_now")
			}
			if by != nil && strings.TrimSpace(a.WhyNow) == "" {
				return "", errors.New("say in why_now why this cannot wait for the brief")
			}
			turn := ""
			if s.TurnOf != nil {
				turn = s.TurnOf(ctx, call)
			}
			name, _ := s.kept(ctx, call.BotID, call.RoutineID)
			return s.tell(ctx, bot, turn, name, ask{Title: a.Title, Text: a.Text, WhyNow: a.WhyNow, Prepared: a.Prepared, WorkID: strings.Trim(strings.TrimSpace(a.WorkID), "[]"), ActBy: by, Rule: a.Rule})
		})
}

func nextBriefAt(ctx context.Context, s *Service, botID string) string {
	c, err := s.Settings(ctx, botID)
	if err != nil {
		return "tomorrow"
	}
	return nextBrief(c, s.Now().In(s.loc(ctx))).Format("Mon 2 Jan 15:04")
}

func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
