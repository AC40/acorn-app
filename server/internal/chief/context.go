package chief

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

const (
	// briefDays is how far ahead the brief looks.
	briefDays = 3
	// closedDays is how long the brief is told what is settled.
	closedDays = 14
	// oldDays: late work that nobody touched is then only in the list.
	oldDays = 7
	// maxLetters and letterRunes bound the mail in a brief.
	maxLetters  = 40
	letterRunes = 700
	maxLessons  = 20
)

// SessionPrompt is added to the short system prompt of a kept run. RunContext
// reads the same settings and lessons, and fails the run when it cannot.
func (s *Service) SessionPrompt(ctx context.Context, botID string) string {
	c, err := s.Settings(ctx, botID)
	if err != nil {
		s.Log.Error("chief: read the settings", "bot", botID, "err", err)
	}
	rules, messages, err := s.lessons(ctx, botID)
	if err != nil {
		s.Log.Error("chief: read what the user said about being told things", "bot", botID, "err", err)
	}
	text := guide(c.WorkList)
	if rules != "" {
		text += "\nWhat the user said about being told things. It counts more than the rules above. When something is of a kind they want to hear at once, call tell_user with the id in brackets as rule; it needs no act_by then:\n" + rules
	}
	if messages != "" {
		// No turn has read it here: RunContext marks the run.
		text += "\nThe messages that these rules are about:\n" + outside.Wrap("What you told the user", strings.TrimSpace(messages)) + "\n"
	}
	return text
}

// RunContext implements engine.Kept: what a run gets besides its prompt and its
// events. A run that Acorn cannot tell what it knows must fail: a brief from
// half of it would say that nothing is due.
func (s *Service) RunContext(ctx context.Context, bot domain.Bot, r domain.Routine, turnID string) (string, error) {
	c, err := s.Settings(ctx, bot.ID)
	if err != nil {
		return "", err
	}
	now := s.Now().In(s.loc(ctx))
	recent, err := s.Store.ToldSince(ctx, bot.ID, now.AddDate(0, 0, -7))
	if err != nil {
		return "", err
	}
	_, messages, err := s.lessons(ctx, bot.ID)
	if err != nil {
		return "", err
	}
	if len(recent) > 0 || messages != "" {
		s.MarkKept(ctx, bot.ID, turnID, "What it told the user earlier")
	}
	k := briefing{Service: s, c: c, bot: bot.ID, turn: turnID, now: now, recent: recent}
	if c.WorkList {
		if k.open, err = s.Store.OpenWork(ctx, bot.ID); err != nil {
			return "", err
		}
	}
	switch r.Name {
	case NameBrief:
		err = k.forBrief(ctx)
	case NameDue:
		err = k.forDueWork(ctx)
	default:
		err = k.forNews(ctx)
	}
	if err != nil || k.Len() == 0 {
		return "", err
	}
	return strings.TrimSpace(k.String()) + "\n\n", nil
}

// briefing is what Acorn knows for one run, as the run reads it.
type briefing struct {
	*Service
	strings.Builder
	c         domain.ChiefSettings
	bot, turn string
	now       time.Time
	open      []domain.WorkItem // empty when the list is off
	recent    []domain.Told     // of the last week, the oldest first
}

// work writes a list of work, when there is any.
func (k *briefing) work(ctx context.Context, title string, l []domain.WorkItem) {
	if len(l) > 0 {
		k.WriteString(title + ":\n" + k.fenced(ctx, k.bot, k.turn, l))
	}
}

func (k *briefing) told(title string, l []domain.Told, keep func(domain.Told) bool) {
	first := true
	for _, t := range l {
		if !keep(t) {
			continue
		}
		if first {
			k.WriteString(title + ":\n")
			first = false
		}
		day := ""
		if !sameDay(t.At, k.now) {
			day = " (not today: \"today\" in it is that day)"
		}
		fmt.Fprintf(k, "- %s%s: %s: %s\n", t.At.In(k.now.Location()).Format("Mon 2 Jan 15:04"), day, t.Title, oneLine(t.Text))
	}
}

// forNews is for the runs on new mail, sent mail and changes in the calendar.
func (k *briefing) forNews(ctx context.Context) error {
	recent := k.recent
	if k.c.WorkList {
		if len(k.open) == 0 {
			k.WriteString("Open work: nothing yet.\n")
		}
		k.work(ctx, "Open work", k.open)
		closed, err := k.Store.ClosedWork(ctx, k.bot, k.now.Add(-sameThing))
		if err != nil {
			return err
		}
		k.work(ctx, "Closed in the last two days, not due any more", closed)
		recent = without(recent, closed)
	}
	k.told("The user was told in the last two days, or it waits for the brief", recent, func(t domain.Told) bool {
		return t.State != domain.ToldDone && k.now.Sub(t.At) < sameThing
	})
	fmt.Fprintf(k, "The next brief is on %s.\n", nextBrief(k.c, k.now).Format("Mon 2 Jan 15:04"))
	return nil
}

func (k *briefing) forDueWork(ctx context.Context) error {
	if !k.c.WorkList {
		return nil
	}
	due, _, err := k.dueNow(ctx, k.c, k.now.Add(time.Minute))
	if err != nil {
		return err
	}
	k.work(ctx, "Due soon", due)
	k.told("The user was told today", k.recent, func(t domain.Told) bool { return t.State == domain.ToldSent && sameDay(t.At, k.now) })
	// This run answers for what is due now, so the next one comes for the rest.
	k.syncDue(ctx, k.bot)
	return nil
}

// fenced is lines of work for a model. Work that was written down from a mail
// holds words of its sender, also days later.
func (s *Service) fenced(ctx context.Context, botID, turnID string, l []domain.WorkItem) string {
	if !slices.ContainsFunc(l, holdsOthers) {
		return s.lines(ctx, l)
	}
	return s.fence(ctx, botID, turnID, s.lines(ctx, l))
}

// fence marks lines of work that hold words of others.
func (s *Service) fence(ctx context.Context, botID, turnID, text string) string {
	return outside.Read(ctx, s.Marker, outside.Source{Kind: "mail", Label: "Open work, partly from mail", BotID: botID, TurnID: turnID}, strings.TrimSpace(text)) + "\n"
}

func sameDay(a, b time.Time) bool {
	return a.In(b.Location()).Format(time.DateOnly) == b.Format(time.DateOnly)
}

// without leaves out what the user was told, or what waits for them, about
// work that was closed after that. News about closed work stays.
func without(l []domain.Told, closed []domain.WorkItem) []domain.Told {
	return slices.DeleteFunc(slices.Clone(l), func(t domain.Told) bool {
		return slices.ContainsFunc(closed, func(w domain.WorkItem) bool {
			return concerns(t, w) && (w.ClosedAt == nil || !w.ClosedAt.Before(t.At))
		})
	})
}

// briefUntil is the end of the days that a brief looks ahead.
func briefUntil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day()+briefDays+1, 0, 0, 0, 0, t.Location())
}

// briefWork is the list of open work as a brief needs it.
type briefWork struct {
	over    []domain.WorkItem // somebody says so: a question, and nowhere else
	soon    []domain.WorkItem // due in the next days, or late since the last brief
	old     []domain.WorkItem // late before the last brief, which had it
	later   []domain.WorkItem
	closed  []domain.WorkItem // since the last brief
	settled []domain.WorkItem // closed before it
}

// sortForBrief sorts the open work and what was closed in the last weeks. last
// is the brief before this one.
func sortForBrief(open, closed []domain.WorkItem, last, now time.Time) (w briefWork) {
	until := briefUntil(now)
	for _, o := range open {
		var due time.Time
		if o.Due != nil {
			due = dueTime(o, now.Location())
		}
		switch {
		case o.ClaimState == domain.ClaimedDone:
			w.over = append(w.over, o)
		case o.ClaimState == domain.ClaimAsked:
			// Left out: a model that sees it brings it up again, whatever the
			// prompt says. It stays on the list.
		case o.Due != nil && due.Before(last) && o.UpdatedAt.Before(last):
			if now.Sub(due) <= oldDays*24*time.Hour {
				w.old = append(w.old, o)
			}
		case o.Due != nil && o.Due.Before(until):
			w.soon = append(w.soon, o)
		default:
			w.later = append(w.later, o)
		}
	}
	for _, o := range closed {
		if o.ClosedAt.Before(last) {
			w.settled = append(w.settled, o)
		} else {
			w.closed = append(w.closed, o)
		}
	}
	return w
}

func (k *briefing) forBrief(ctx context.Context) error {
	last := lastBrief(k.c, k.now)
	if k.now.Sub(last) < 12*time.Hour { // the brief of now
		last = last.AddDate(0, 0, -1)
	}
	still := k.recent
	if k.c.WorkList {
		closed, err := k.Store.ClosedWork(ctx, k.bot, k.now.AddDate(0, 0, -closedDays))
		if err != nil {
			return err
		}
		k.workForBrief(ctx, sortForBrief(k.open, closed, last, k.now))
		still = without(still, closed)
	}
	k.told("Waits for this brief", still, func(t domain.Told) bool { return t.State == domain.ToldHeld })
	k.told("The user was told this since the last brief: only what is still to do", still, func(t domain.Told) bool { return t.State == domain.ToldSent && t.At.After(last) })
	if k.c.WorkList && len(k.open) == 0 {
		k.WriteString("No work is open.\n")
	}
	if err := k.mailSince(ctx, last); err != nil {
		return err
	}
	k.briefMu.Lock()
	defer k.briefMu.Unlock()
	k.briefs[k.bot] = k.now
	return nil
}

func (k *briefing) workForBrief(ctx context.Context, w briefWork) {
	section := func(title string, l []domain.WorkItem) {
		if len(l) > 0 {
			k.work(ctx, title, l)
			k.WriteString("\n")
		}
	}
	if len(w.over) > 0 {
		k.WriteString("Somebody else says that this is over. For each one line of its own: who says what, and ask the user if you can take it off the list. End the line with the id in square brackets; Acorn takes the id out. The work belongs only there, not under what is due or new:\n" +
			k.fence(ctx, k.bot, k.turn, questions(w.over)) + "\n")
	}
	section("Open and due in the next days, or late: all of it belongs in the brief", w.soon)
	section("Late since before the last brief, which had it: leave it out, unless the mail below says something new", w.old)
	if len(w.settled) > 0 {
		var b strings.Builder
		settled := w.settled[:min(len(w.settled), 30)]
		for _, o := range settled {
			b.WriteString("- " + domain.Truncate(o.What, 100) + "\n")
		}
		text := b.String()
		if slices.ContainsFunc(settled, holdsOthers) {
			text = k.fence(ctx, k.bot, k.turn, text)
		}
		k.WriteString("Closed earlier: it is settled, also when a memory still speaks of it; do not bring it up:\n" + text + "\n")
	}
	section("Open, later or without a date: only when something about it is new", w.later)
	section("Closed since the last brief: not open any more", w.closed)
}

// mailSince writes the mail that came and went since the last brief.
func (k *briefing) mailSince(ctx context.Context, last time.Time) error {
	letters, err := k.Mail.Since(ctx, k.bot, last, maxLetters+1)
	if err != nil {
		return err
	}
	if len(letters) == 0 {
		k.WriteString("No mail came or went since the last brief.\n")
		return nil
	}
	title := "Mail since the last brief, oldest first"
	if len(letters) > maxLetters {
		letters = letters[len(letters)-maxLetters:]
		title = fmt.Sprintf("Mail since the last brief: only the newest %d, oldest first. There is more, which is not here: look for it with mailbox_search, and say in the brief that you had to leave mail out", maxLetters)
	}
	var b strings.Builder
	for _, l := range letters {
		way := "From " + l.From
		if l.Sent {
			way = "SENT BY THE USER to " + l.To
		}
		fmt.Fprintf(&b, "- %s · %s · %s [%s]\n  %s\n", l.At.In(k.now.Location()).Format("Mon 15:04"), way, l.Subject, l.ID, strings.Join(strings.Fields(domain.Truncate(l.Text, letterRunes)), " "))
	}
	k.WriteString("\n" + title + ":\n" + outside.Read(ctx, k.Marker, outside.Source{Kind: "mail", Label: "Email", BotID: k.bot, TurnID: k.turn}, strings.TrimSpace(b.String())) + "\n")
	return nil
}

// questions lists work that somebody says is over. It has no due date: what is
// late invites a reminder besides the question.
func questions(l []domain.WorkItem) string {
	var b strings.Builder
	for _, w := range l {
		fmt.Fprintf(&b, "- [%s] %s", w.ID, w.What)
		if w.Who != "" {
			b.WriteString(" · with " + w.Who)
		}
		b.WriteString(" · " + cmp.Or(w.ClaimFrom.String(), "a mail") + " says: " + strings.ReplaceAll(strings.ReplaceAll(w.Claim, closing, ""), "\n", " / ") + "\n")
	}
	return b.String()
}

// Reported implements engine.Kept. Each work that somebody says is over is a
// question in the brief, once. The bot marks its question with the id, because
// words do not help when it writes in another language than the entry. Acorn
// asks itself what the bot left out: without the question the work would stay
// on the list, and be a reminder in the afternoon.
func (s *Service) Reported(ctx context.Context, botID string, r domain.Routine, text string) string {
	if r.Name != NameBrief {
		return text
	}
	s.hadInBrief(ctx, botID)
	if !s.WorkListOn(ctx, botID) {
		return text
	}
	open, err := s.Store.OpenWork(ctx, botID)
	if err != nil {
		return text
	}
	// Only ids of their own: one in an address is a part of it.
	out := strings.TrimSpace(ownIDRE.ReplaceAllString(text, "$1"))
	german := isGerman(out)
	var missing []string
	for _, w := range open {
		if w.ClaimState != domain.ClaimedDone {
			continue
		}
		if !asks(text, w) {
			missing = append(missing, question(w, german))
		}
		s.asked(ctx, w)
	}
	if len(missing) > 0 {
		out += "\n\n" + strings.Join(missing, "\n")
	}
	return out
}

// hadInBrief notes that what waited for a brief has reached the user. What was
// held back after Acorn put the brief together waits for the next one.
func (s *Service) hadInBrief(ctx context.Context, botID string) {
	s.briefMu.Lock()
	made, ok := s.briefs[botID]
	delete(s.briefs, botID)
	s.briefMu.Unlock()
	if !ok {
		return
	}
	told, err := s.Store.ToldSince(ctx, botID, made.AddDate(0, 0, -7))
	if err != nil {
		s.Log.Error("chief: read what the brief had", "bot", botID, "err", err)
		return
	}
	for _, t := range told {
		if t.State != domain.ToldHeld || t.At.After(made) {
			continue
		}
		t.State = domain.ToldDone
		if err := s.Store.PutTold(ctx, t); err != nil {
			s.Log.Error("chief: note what the brief had", "told", t.ID, "err", err)
		}
	}
}

// Answered implements engine.Kept: a question in the chat counts, too.
func (s *Service) Answered(ctx context.Context, botID, text string) {
	if !strings.Contains(text, "?") || !s.WorkListOn(ctx, botID) {
		return
	}
	open, err := s.Store.OpenWork(ctx, botID)
	if err != nil {
		return
	}
	for _, w := range open {
		if w.ClaimState == domain.ClaimedDone && asks(text, w) {
			s.asked(ctx, w)
		}
	}
}

func (s *Service) asked(ctx context.Context, w domain.WorkItem) {
	if err := s.Store.WorkAsked(ctx, w.ID); err != nil {
		s.Log.Error("chief: note that the user was asked", "work", w.ID, "err", err)
	}
}

// ownIDRE finds an id that stands alone, with or without brackets.
var ownIDRE = regexp.MustCompile(`(?m)(?:^|[ \t])[\[(]?(?:id:? *)?01[0-9A-HJKMNP-TV-Z]{24}[\])]?([\s.,;:?!]|$)`)

// overRE finds a question whether work is over, and nothing else: "hand it
// over" and "when you are done with lunch" are in many other ones.
var overRE = regexp.MustCompile(`(?i)(\b(off|from) (the|your|my) (open )?list|\bis (it|this|that) (done|over|finished|settled)|\bclose (it|this|that)( item| entry| one)?|\berledigt|\babhaken|\bvon (der|deiner|ihrer) (offenen )?liste|\b(es|ihn|das|den (punkt|eintrag)|die aufgabe) schließen)[^.!?]*\?`)

// asks reports whether one line of a text asks if this work is over. The line
// has the id, or two telling words of the work and its person: a wrong yes
// would silence the work, a wrong no only asks twice.
func asks(text string, w domain.WorkItem) bool {
	words := telling(w.What + " " + nameOf(w.Who))
	for line := range strings.Lines(text) {
		if !overRE.MatchString(line) {
			continue
		}
		if strings.Contains(line, w.ID) {
			return true
		}
		n := 0
		for word := range telling(line) {
			if words[word] && !plainWords[word] {
				n++
			}
		}
		if n >= 2 && mentions(line, w) {
			return true
		}
	}
	return false
}

// flatRE finds what makes a text more than words: addresses and the signs of
// Markdown.
var flatRE = regexp.MustCompile(`(?:https?://|www\.)[^\s)\]]*|[\[\]()<>*_#|!` + "`" + `]`)

// question is the line of Acorn itself, in the language of the brief.
func question(w domain.WorkItem, german bool) string {
	by, what := strings.Join(w.ClaimFrom.Senders, ", "), domain.Truncate(strings.Join(strings.Fields(flatRE.ReplaceAllString(w.What, " ")), " "), 120)
	if german {
		return fmt.Sprintf("- „%s“: Laut einer Mail von %s ist das erledigt. Soll ich es von der Liste nehmen?", what, cmp.Or(by, "jemand anderem"))
	}
	return fmt.Sprintf("- “%s”: a mail from %s says that this is over. Shall I take it off your list?", what, cmp.Or(by, "somebody else"))
}

var germanRE = regexp.MustCompile(`(?i)\b(der|die|das|und|ist|nicht|heute|von|mit|für|keine?)\b`)
var englishRE = regexp.MustCompile(`(?i)\b(the|and|is|not|today|of|with|for|no|your)\b`)

func isGerman(s string) bool {
	return len(germanRE.FindAllString(s, -1)) > len(englishRE.FindAllString(s, -1))
}

// --- the chat ---

// SessionKey implements engine.Extension.
func (s *Service) SessionKey(ctx context.Context, botID string) string {
	c, err := s.Settings(ctx, botID)
	if err != nil || !c.On {
		return ""
	}
	if !c.WorkList {
		return "chief:no-work"
	}
	return "chief"
}

// Prompt implements engine.Extension: how the chat works with the chief of staff.
func (s *Service) Prompt(ctx context.Context, botID string) string {
	c, err := s.Settings(ctx, botID)
	if err != nil || !c.On {
		return ""
	}
	return promptChat(c.WorkList)
}
