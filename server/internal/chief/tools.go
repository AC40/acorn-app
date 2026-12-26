package chief

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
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
	name, ok := p.S.kept(ctx, botID, tools.CallOf(ctx).RoutineID())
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

var (
	reads = domain.ToolClass{Effect: domain.Reads}
	works = domain.ToolClass{Effect: domain.Works}
)

func tool[T any](name, desc string, in json.RawMessage, c domain.ToolClass, f func(ctx context.Context, call tools.Call, a T) (string, error)) tools.Tool {
	return tools.Bind(tools.Tool{Name: name, Description: desc, InputSchema: in, Class: c,
		Answer: tools.Clean, // the list of work is clean, and it marks what is from others line by line
		Handler: tools.Handle(sayError, func(ctx context.Context, call tools.Call, a T) (tools.Result, error) {
			out, err := f(ctx, call, a)
			return tools.Text(out), err
		})})
}

func sayError(err error) string {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "There is no work with this id. work_list shows what is open."
	case errors.Is(err, store.ErrConflict):
		return "Not changed: somebody else has changed this work in the meantime. Look at work_list, and call again when it is still needed."
	}
	return err.Error()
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
	owner := tools.Props{"type": "string", "enum": []string{domain.WorkOfUser, domain.WorkOfOther, domain.WorkOfBot},
		"description": "Who has to do it: the user (default), the other person, or you."}
	return []tools.Tool{
		tool("work_list", "List the user's open work: what they promised, what others promised them, what has a deadline. closed: true also shows what ended in the last two weeks.",
			tools.Schema(tools.Props{"closed": tools.Props{"type": "boolean"}}), reads,
			func(ctx context.Context, call tools.Call, a struct {
				Closed bool `json:"closed"`
			}) (string, error) {
				open, err := s.Store.OpenWork(ctx, call.BotID)
				if err != nil {
					return "", err
				}
				out := "Nothing is open.\n"
				if len(open) > 0 {
					out = "Open:\n" + s.show(ctx, call, open...)
				}
				if a.Closed {
					l, err := s.Store.ClosedWork(ctx, call.BotID, s.Now().AddDate(0, 0, -14))
					if err != nil {
						return "", err
					}
					out += "Closed:\n" + s.show(ctx, call, l...)
				}
				return out, nil
			}),
		tool("work_add", "Put something on the list of open work: a promise of the user, a promise to them, a deadline, an answer somebody waits for. Not for dates in the calendar, wishes, news, or offers in advertising. One entry for one thing.",
			tools.Schema(tools.Props{"what": tools.Str("What has to be done, in one short sentence that says enough by itself. One thing: two things are two entries, and that somebody also wants to know if a day suits is no part of it."), "who": tools.Str("The other person: who waits for it, or who has to do it, also a school or a company. Name, and mail address if you know it."),
				"owner": owner, "due": tools.Str(dueHelp), "note": tools.Str("Only what helps to do it."),
				"other": tools.Flag("Set it only after Acorn has asked: it is another thing than the one that is open.")}, "what"), works, s.toolAdd),
		tool("work_update", "Change a piece of open work: a new date, another person, more detail. With only the id when the user says that it is still open.",
			tools.Schema(tools.Props{"id": tools.Str("Id from work_list."), "what": tools.Str("The new text."), "who": tools.Str("The other person."), "owner": owner, "due": tools.Str(dueHelp + " \"\" takes the date away."), "note": tools.Str("The new note.")}, "id"), works, s.toolUpdate),
		tool("work_done", "Take a piece of work off the list, because it is done, answered, or no longer needed.",
			tools.Schema(tools.Props{"id": tools.Str("Id from work_list."), "how": tools.Str("How it ended, in a few words: \"sent on Tuesday\", \"Anna has cancelled it\".")}, "id", "how"), works, s.toolDone),
	}
}

// ruleTool keeps what the user says about being told things. It works only
// in a turn of the user: nobody else teaches the bot when to speak.
func (s *Service) ruleTool() tools.Tool {
	return tool("tell_me_rule", "Keep what the user says about being told things: what to tell at once, sooner, or not at all. Only in their own words of this message.",
		tools.Schema(tools.Props{"kind": map[string]any{"type": "string", "enum": []string{domain.FeedbackAlways, domain.FeedbackSooner, domain.FeedbackNotUseful, domain.FeedbackNote}},
			"about": tools.Str("What kind of thing, so that it can be used for the next one like it.")}, "kind", "about"), works,
		func(ctx context.Context, call tools.Call, a struct {
			Kind  string `json:"kind"`
			About string `json:"about"`
		}) (string, error) {
			from, user := s.reading(ctx, call)
			if !user || call.RoutineID() != "" {
				return "", errors.New("only the user can say this, in the chat")
			}
			if len(from) > 0 && !s.userMeans(ctx, call, Change{Kind: ChangeRule, New: a.Kind + ": " + a.About}, from) {
				return "", errors.New("not kept: " + notSaid)
			}
			_, err := s.Teach(ctx, call.BotID, a.Kind, a.About)
			return "Kept.", err
		})
}

func (s *Service) toolAdd(ctx context.Context, call tools.Call, a workArgs) (string, error) {
	w := domain.WorkItem{ID: domain.NewID(), BotID: call.BotID, Owner: domain.WorkOfUser, Source: domain.WorkSource{By: domain.WorkByChat}, State: domain.WorkOpen}
	if err := s.fill(ctx, &w, a); err != nil {
		return "", err
	}
	s.fromOutside(ctx, call, &w)
	open, err := s.Store.OpenWork(ctx, call.BotID)
	if err != nil {
		return "", err
	}
	_, user := s.reading(ctx, call)
	if !user && len(open) >= maxOpen {
		return "Not added: the list is full. Tell the user with tell_user.", nil
	}
	for _, o := range open {
		if alike(o.What+" "+o.Who, w.What+" "+w.Who) && (w.Due == nil || o.Due == nil || o.Due.Equal(*w.Due)) {
			if user && !ofUser(o) && ofUser(w) {
				// A mail was first. Now it is the user's, in their words.
				w.ID, w.CreatedAt, w.UpdatedAt = o.ID, o.CreatedAt, o.UpdatedAt
				out := "It was on the list from a mail, as " + o.ID + ". Now it is there in the words of the user."
				if w.Due == nil && o.Due != nil {
					// The date is only the mail's.
					day := s.dueText(ctx, o)
					w.Claim, w.ClaimFrom = "due "+day, o.ClaimFrom
					if w.ClaimFrom.IsZero() {
						w.ClaimFrom = o.Source
					}
					out += " The mail named a date, " + day + ". It is kept as a claim. Ask the user if it is right."
				}
				return out, s.saveFor(ctx, call, w)
			}
			return "It is on the list already. Use work_update when something is different:\n" + s.show(ctx, call, o), nil
		}
	}
	if !a.Other {
		for _, o := range open {
			if samePerson(o.Who, w.Who) && o.Owner == w.Owner && sameDue(o, w, s.loc(ctx)) {
				return "Not added yet. This is open with the same person and due about then:\n" + s.show(ctx, call, o) + "If it is the same thing, use work_update when something is new. If it is another thing, call work_add again with other: true.", nil
			}
		}
	}
	if !a.Other && call.RoutineID() != "" {
		// A thank-you for something done is easily read as something new to do.
		closed, err := s.Store.ClosedWork(ctx, call.BotID, s.Now().Add(-sameThing))
		if err != nil {
			return "", err
		}
		for _, o := range closed {
			if samePerson(o.Who, w.Who) {
				return "Not added yet. This was settled with the same person in the last two days:\n" + s.show(ctx, call, o) + "A thank-you for it, or a goodbye until a meeting, is no work. When there is something else to do, and you can say what, call work_add again with other: true.", nil
			}
		}
	}
	return "Added.", s.saveFor(ctx, call, w)
}

// show writes work into the answer of a tool.
func (s *Service) show(ctx context.Context, call tools.Call, l ...domain.WorkItem) string {
	return s.fenced(ctx, call.BotID, s.Engine.TurnOf(ctx, call), l)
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
	_, user := s.reading(ctx, call)
	oldDay := a.Due == nil && w.Due != nil
	s.onlyChanges(ctx, &a, w)
	onlyNote := changeText(a, "") == ""
	if user && w.ClaimState != "" && onlyNote && domain.Deref(a.Note) == "" {
		// The user says that it is still open: the reminder comes back.
		w.ClaimState = ""
		return "It is open, and the user is reminded again.", s.saveFor(ctx, call, w)
	}
	may := s.mayChange(ctx, call, w, Change{Kind: ChangeUpdate, Title: titleOf(w), New: s.updateText(ctx, a, w), Others: s.otherWork(ctx, call, w)})
	// Read after the check: another call of the same turn can open a mail
	// meanwhile.
	from, _ := s.reading(ctx, call)
	if !may {
		switch {
		case !onlyNote:
			return s.notTheirs(ctx, call, w, ChangeUpdate, "it was to be changed: "+changeText(a, ""))
		case !user:
			keepApart(&w, from, &a)
			return "Changed.", s.saveFor(ctx, call, w)
		case a.Note != nil:
			return "Not changed: the note is not from the user. Nothing is missing: the work, the person and the day are as before. Do not ask the user about it.", nil
		}
		return s.notTheirs(ctx, call, w, ChangeUpdate, "it was to be changed")
	}
	// The check has not seen a note that came with a change.
	unseen := len(from) > 0 && a.Note != nil && !onlyNote
	if user {
		userDealtWith(&w)
		if unseen && ofUser(w) {
			w.Source = domain.WorkSource{By: domain.WorkByChatFacts}
		}
	} else if len(from) > 0 && ofUser(w) {
		keepApart(&w, from, &a) // the words of the user stay as they are
	}
	if unseen && a.Note != nil {
		a.Note = domain.Ptr(addNote(w.Note, *a.Note)) // so it takes nothing away
	}
	if err := s.fill(ctx, &w, a); err != nil {
		return "", err
	}
	w.ClaimState = "" // somebody who can say so still works on it
	if a.What != nil || a.Who != nil || a.Note != nil {
		s.fromOutside(ctx, call, &w)
	}
	out := "Changed."
	if oldDay && domain.Deref(a.Owner) == domain.WorkOfOther {
		out += " It still has the day from before, " + s.dueText(ctx, w) + ". If the other person has another one or none, change due."
	}
	if a.Note != nil && call.RoutineID() != "" {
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
		return "It was closed before:\n" + s.show(ctx, call, w), nil
	}
	// The check judges which work it is and that the user says it is over. How
	// the bot puts that in words is no question for it, and is not kept when it
	// can come from a text of others.
	asked := call
	asked.Args, _ = json.Marshal(map[string]string{"id": w.ID})
	if !s.mayChange(ctx, asked, w, Change{Kind: ChangeDone, Title: titleOf(w), Others: s.otherWork(ctx, call, w)}) {
		return s.notTheirs(ctx, call, w, ChangeDone, closing+a.How)
	}
	if from, user := s.reading(ctx, call); user && len(from) > 0 {
		a.How = "the user said so"
	}
	now := s.Now()
	w.State, w.Closed, w.ClosedAt = domain.WorkDone, domain.Truncate(strings.TrimSpace(a.How), 200), &now
	s.fromOutside(ctx, call, &w)
	open, err := s.Store.OpenWork(ctx, call.BotID)
	if err != nil {
		return "", err
	}
	twins := slices.DeleteFunc(open, func(o domain.WorkItem) bool {
		return o.ID == w.ID || !alike(o.What+" "+o.Who, w.What+" "+w.Who) && !(samePerson(o.Who, w.Who) && o.Owner == w.Owner && sameDue(o, w, s.loc(ctx)))
	})
	out := "Closed."
	if len(twins) > 0 {
		out += " Still open, and close to it:\n" + s.show(ctx, call, twins...) + "When this ended one of them too, close that as well."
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
			return invalid("owner is user, other or bot")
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
		return invalid("say what has to be done")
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
	return nil, false, invalid("a date looks like \"2026-03-14 17:00\" or \"2026-03-14\"")
}

// keepForgotten takes out of new texts what the user told the bot to forget:
// an old mail must not bring it back.
func (s *Service) keepForgotten(ctx context.Context, botID string, texts ...*string) (err error) {
	for _, t := range texts {
		if *t != "" && err == nil {
			*t, err = s.StillForgotten(ctx, botID, *t)
		}
	}
	return err
}

// saveFor saves what a tool changed.
func (s *Service) saveFor(ctx context.Context, call tools.Call, w domain.WorkItem) error {
	if err := s.keepForgotten(ctx, w.BotID, &w.What, &w.Who, &w.Note, &w.Closed, &w.Claim); err != nil {
		return err
	}
	by := domain.ChangedByChat
	if call.RoutineID() != "" {
		by = domain.ChangedByRun
	}
	return s.save(ctx, w, by)
}

// save stores a piece of work and sets when it is due next. UpdatedAt is the
// time of the last change that the caller has seen, or zero for new work: the
// check of a change can take seconds, and what the user does in the app
// meanwhile must not be written over (store.ErrConflict).
func (s *Service) save(ctx context.Context, w domain.WorkItem, by string) (err error) {
	read := w.UpdatedAt
	w.UpdatedAt, w.ChangedBy = s.Now(), by
	if !w.UpdatedAt.After(read) {
		w.UpdatedAt = read.Add(time.Millisecond)
	}
	if read.IsZero() {
		w.CreatedAt = w.UpdatedAt
		err = s.Store.PutWork(ctx, w)
	} else {
		err = s.Store.ChangeWork(ctx, w, read)
	}
	if err != nil {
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
		tools.Schema(tools.Props{"title": tools.Str("What it is about, in a few words."), "text": tools.Str("What has happened and what they have to do, in one or two sentences, with names, times and places. Only this one thing: other work of the same person has its own time."),
			"why_now": tools.Str("Why it cannot wait, in one short sentence for the user."), "act_by": tools.Str("Until when they can still act, \"2026-03-14 15:30\". Only when waiting for the next brief would do harm."),
			"prepared": tools.Str("What you have ready for them: a draft, a phone number, a document. Leave it out when there is nothing."), "work_id": tools.Str("Id of the open work it is about."),
			"rule": tools.Str("Only when one of the user's rules under \"What the user said about being told things\" asks for exactly this: its id.")}, "title", "text"), works,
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
			wished, err := s.wished(ctx, call.BotID, a.Rule)
			if err != nil {
				return "", err
			}
			if by == nil && strings.TrimSpace(a.WhyNow) != "" && !wished {
				c, err := s.Settings(ctx, call.BotID)
				if err != nil {
					return "", err
				}
				next := nextBrief(c, s.Now().In(s.loc(ctx)))
				return "", errors.New("not told and not kept yet: you say why it cannot wait, but not until when it matters. If it matters before the next brief (" + next.Format("Mon 2 Jan 15:04") + "), call again with act_by, for example the time of what has changed. If the brief is early enough, call again without why_now")
			}
			if by != nil && strings.TrimSpace(a.WhyNow) == "" {
				return "", errors.New("say in why_now why this cannot wait for the brief")
			}
			name, _ := s.kept(ctx, call.BotID, call.RoutineID())
			return s.tell(ctx, bot, s.Engine.TurnOf(ctx, call), name, ask{Title: a.Title, Text: a.Text, WhyNow: a.WhyNow, Prepared: a.Prepared, WorkID: strings.TrimSpace(a.WorkID), ActBy: by, Rule: a.Rule})
		})
}
