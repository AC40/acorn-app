package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

const cardLimit = 3400

const cardTail = 400

type card struct {
	spans   []span
	buttons []button
	room    int
	cut     bool
}

type span struct {
	look look
	text string
}

type look int

const (
	plain look = iota
	bold
	italic
	code
	block
	quote
	longQuote
)

func (l look) ownLines() bool { return l >= block }

type button struct {
	text string
	data string
	main bool
}

func answerButton(r domain.ApprovalRequest, text, answer string) button {
	return button{text: text, data: "ap:" + r.ID + ":" + answer}
}

func (c *card) write(l look, text string) *card {
	if n := len(c.spans); n > 0 && c.spans[n-1].look == l && !l.ownLines() {
		c.spans[n-1].text += text
	} else if text != "" {
		c.spans = append(c.spans, span{l, text})
	}
	return c
}

func (c *card) add(l look, before, text, after string) *card {
	left := c.room - units(before) - units(after)
	if left < 2 {
		c.cut = true
		return c
	}
	text, cut := cutTo(text, left)
	c.cut = c.cut || cut
	c.room = left - units(text)
	return c.write(l, before+text+after)
}

func (c *card) text() string {
	var b strings.Builder
	for _, s := range c.spans {
		if s.look.ownLines() {
			b.WriteString("\n")
		}
		b.WriteString(s.text)
	}
	return b.String()
}

func (c *card) closed(line string) *card {
	end := &card{spans: slices.Clone(c.spans)}
	return end.write(plain, "\n\n"+line)
}

func (c *card) ofTask(title string) {
	c.write(plain, "\n").write(italic, "Background task: "+domain.Truncate(title, 60))
}

func cutTo(s string, n int) (string, bool) {
	if units(s) <= n {
		return s, false
	}
	n--
	for i, r := range s {
		if n -= utf16.RuneLen(r); n < 0 {
			return s[:i] + "…", true
		}
	}
	return s, false
}

func approvalCard(bot string, r domain.ApprovalRequest, loc *time.Location, w chatWords) *card {
	var c *card
	switch r.Kind {
	case approvals.KindQuestion:
		c = questionCard(bot, r, w)
	case approvals.KindSecretRequest:
		ask := r.SecretRequest
		c = (&card{}).write(plain, "🔑 ").write(bold, bot).write(plain, " needs the secret ").write(code, ask.Name)
		if ask.Label != "" && ask.Label != ask.Name {
			c.write(plain, " ("+ask.Label+")")
		}
		if r.Reason != "" {
			c.write(plain, "\n").write(italic, "“"+domain.Truncate(r.Reason, maxReason)+"”")
		}
		c.write(plain, "\n\nOpen Acorn to enter it. "+w.secretCardMarker())
		c.buttons = []button{answerButton(r, "Not now", "d")}
	default:
		c = actionCard(bot, r)
	}
	if t := expiryText(r, loc); t != "" {
		c.write(plain, "\n").write(italic, t)
	}
	return c
}

const maxReason = 500

func actionCard(bot string, r domain.ApprovalRequest) *card {
	c := (&card{room: cardLimit - cardTail - units(bot)}).write(plain, "🔐 ").write(bold, bot)
	preview := domain.Deref(r.Preview)
	always := len(r.RuleChoices) > 0
	var m approvals.Email
	files := r.Kind == approvals.KindMail && json.Unmarshal(r.Input, &m) == nil && len(m.Files) > 0
	warn := func() {
		for _, w := range r.Warnings {
			c.add(plain, "\n⚠️ ", w.Text, "")
		}
	}
	if r.Class.SendsAsUser() {
		always = false
		c.add(plain, " wants to: ", r.Title, "")
		warn()
		c.add(quote, "", preview, "")
	} else {
		what := r.Summary
		if what == "" {
			what = r.Title
		}
		c.add(plain, " wants to ", what, "")
		if r.Reason != "" {
			c.write(plain, "\n").add(italic, "“", domain.Truncate(r.Reason, maxReason), "”")
		}
		if !strings.Contains(what, preview) {
			c.add(block, "", preview, "")
		}
		for _, ch := range r.Changes {
			c.add(quote, "", changeText(ch), "")
		}
		if body := emailPreview(r); body != "" {
			c.add(longQuote, "", body, "")
		}
		warn()
	}
	deny := answerButton(r, "Deny", "d")
	if c.cut {
		c.write(plain, "\n\nThis is longer than what fits here. Open Acorn to read all of it and to allow it.")
		c.buttons = []button{deny}
		return c
	}
	if files {
		c.write(plain, "\n\nOpen Acorn to look at the files and to allow it.")
		c.buttons = []button{deny}
		return c
	}
	if r.ShownInFull != nil && !*r.ShownInFull {
		c.write(plain, "\n\nOpen Acorn to see all of it and to allow it.")
		c.buttons = []button{deny}
		return c
	}
	once := answerButton(r, "Allow once", "o")
	if r.Kind == approvals.KindSite {
		once.text = "Allow"
	}
	once.main = true
	c.buttons = []button{once}
	if always {
		covers := "“Always allow” covers: " + r.RuleChoices[0].Title + ", for " + bot + "."
		if units(covers) <= cardTail-expiryRoom {
			c.write(plain, "\n\n").write(italic, covers)
			c.buttons = append(c.buttons, answerButton(r, "Always allow", "a"))
		}
	}
	c.buttons = append(c.buttons, deny)
	return c
}

func changeText(c domain.ApprovalChange) string {
	if c.Before == "" {
		return c.Label + ": " + c.After
	}
	return c.Label + "\nBefore: " + c.Before + "\nAfter: " + c.After
}

func emailPreview(r domain.ApprovalRequest) string {
	var m approvals.Email
	if !r.Class.SendsEmail() || json.Unmarshal(r.Input, &m) != nil {
		return ""
	}
	return "Subject: " + m.Subject + "\n\n" + m.Text
}

const expiryRoom = 40

func expiryText(r domain.ApprovalRequest, loc *time.Location) string {
	if r.ExpiresAt == nil {
		return ""
	}
	format := "15:04"
	if r.ExpiresAt.Sub(r.CreatedAt) > 12*time.Hour {
		format = "Mon 15:04"
	}
	return "Open until " + r.ExpiresAt.In(loc).Format(format) + "."
}

func questionCard(bot string, r domain.ApprovalRequest, w chatWords) *card {
	for _, limit := range []int{0, 600, 150, 40} {
		if c := questionText(bot, r, w, limit); units(c.text()) <= cardLimit {
			return c
		}
	}
	c := (&card{}).write(plain, "❓ ").write(bold, bot).write(plain, " has questions that are longer than what fits here. Open Acorn to read and answer them.")
	c.buttons = []button{answerButton(r, "Dismiss", "x")}
	return c
}

func questionText(bot string, r domain.ApprovalRequest, w chatWords, limit int) *card {
	short := func(s string) string {
		if limit > 0 {
			s = domain.Truncate(s, limit)
		}
		return s
	}
	c := (&card{}).write(plain, "❓ ").write(bold, bot).write(plain, " asks:")
	hint := ""
	if len(r.Questions) > 0 {
		many := len(r.Questions) > 1
		for i, q := range r.Questions {
			c.write(plain, "\n")
			if many {
				c.write(plain, "\n").write(bold, fmt.Sprintf("%d.", i+1)).write(plain, " ")
			}
			c.write(plain, short(q.Text))
			for j, o := range q.Options {
				c.write(plain, fmt.Sprintf("\n   %d) %s", j+1, short(o.Name)))
			}
			if q.Multiple {
				c.write(plain, "\n   ").write(italic, "Several are possible.")
			}
		}
		hint = w.reply + " with the numbers (for example 1, 3) or your own words."
		if many {
			hint = w.reply + " with one line for each question: the numbers or your own words."
		}
	} else {
		c.write(plain, "\n"+short(r.Title))
		for i, o := range r.Options {
			if o.Kind == "text" {
				hint = w.reply + " to answer."
				continue
			}
			c.buttons = append(c.buttons, answerButton(r, o.Name, fmt.Sprintf("q%d", i)))
		}
	}
	if limit > 0 {
		c.write(plain, "\n\nThis is longer than what fits here. Open Acorn to read all of it.")
	}
	if hint != "" {
		c.write(plain, "\n\n").write(italic, hint)
	}
	c.buttons = append(c.buttons, answerButton(r, "Dismiss", "x"))
	return c
}

func resultLine(r domain.ApprovalRequest) string {
	answer, _ := cutTo(domain.Deref(r.Answer), 500)
	switch r.State {
	case domain.ApprovalAllowed:
		switch {
		case r.Kind == approvals.KindSecretRequest:
			return "✅ Saved in Acorn"
		case r.Kind == approvals.KindQuestion:
			for _, o := range r.Options {
				if o.ID == answer {
					answer = o.Name
				}
			}
			if n := len(r.Attachments); n == 1 {
				answer = strings.TrimSpace(answer + " (with a file)")
			} else if n > 1 {
				answer = strings.TrimSpace(fmt.Sprintf("%s (with %d files)", answer, n))
			}
			return "✅ Answered: " + answer
		case domain.Deref(r.RuleID) != "":
			return "✅ Always allowed"
		case len(r.Edits) > 0:
			return "✅ Allowed once, with your changes"
		}
		return "✅ Allowed once"
	case domain.ApprovalDenied:
		line := "❌ Denied"
		switch {
		case r.Kind == approvals.KindQuestion:
			return "Dismissed"
		case r.Kind == approvals.KindSecretRequest:
			return "Not now"
		case domain.Deref(r.RuleID) != "":
			line = "❌ Always denied"
		}
		if answer != "" {
			line += ": " + answer
		}
		return line
	case domain.ApprovalExpired:
		return "⌛ Expired"
	case domain.ApprovalCancelled:
		return "Cancelled"
	}
	return ""
}

type sentCard struct {
	ChannelID string `json:"channelId"`
	Chat      string `json:"chat"`
	Message   string `json:"message"`
	Question  bool   `json:"question,omitempty"`
	Secret    bool   `json:"secret,omitempty"`
	ChatID    int64  `json:"chatId,omitempty"`
	MessageID int64  `json:"messageId,omitempty"`
}

func (c sentCard) at() place {
	if c.Message == "" {
		return tgPlace(c.ChatID, c.MessageID)
	}
	return place{Chat: c.Chat, Message: c.Message}
}

func (c sentCard) is(channelID string, at place) bool {
	return c.ChannelID == channelID && c.at() == place{Chat: at.Chat, Message: at.Message}
}

const cardPrefix = "chanappr:"

func (s *Service) cardLock(channelID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.cardLocks[channelID]
	if l == nil {
		l = &sync.Mutex{}
		s.cardLocks[channelID] = l
	}
	return l
}

func (s *Service) awaitCard(channelID string) {
	l := s.cardLock(channelID)
	l.Lock()
	defer l.Unlock()
}

func (s *Service) cardOf(ctx context.Context, ar domain.ApprovalRequest, w chatWords) *card {
	c := approvalCard(s.botName(ctx, ar.BotID), ar, usertz.Location(ctx, s.Store), w)
	if task, err := s.Store.TaskByThread(ctx, ar.ThreadID); err == nil {
		c.ofTask(task.Title)
	}
	return c
}

func (s *Service) sendCard(ctx context.Context, r record, ar domain.ApprovalRequest) {
	m := r.chat()
	c, err := m.open(ctx, s, s.AppOnline(ctx))
	if err != nil {
		s.Log.Warn("channels: approval card not sent", "channel", r.ID, "err", err)
		return
	}
	card := s.cardOf(ctx, ar, m.words())
	lock := s.cardLock(r.ID)
	lock.Lock()
	defer lock.Unlock()
	for _, to := range m.chats() {
		at, err := c.sendCard(ctx, to, card)
		if err != nil {
			s.Log.Warn("channels: approval card not sent", "channel", r.ID, "err", err)
			_ = c.say(ctx, to, s.botName(ctx, ar.BotID)+" needs your approval. Open Acorn to read and answer it.")
			continue
		}
		secret := ar.Kind == approvals.KindSecretRequest
		err = s.cards.keep(ctx, ar.ID, sentCard{ChannelID: r.ID, Chat: at.Chat, Message: at.Message, Question: ar.Kind == approvals.KindQuestion, Secret: secret})
		if err == nil && secret {
			_, err = s.update(ctx, r.ID, false, func(r *record) bool { return r.chat().noteSecret(at) })
		}
		if err != nil {
			s.Log.Error("channels: approval card not stored", "channel", r.ID, "err", err)
			_ = c.closeCard(ctx, at, card.closed("Open Acorn to answer this."))
		}
	}
}

type cardStore struct {
	mu       sync.Mutex
	settings *store.Store
}

func (c *cardStore) keep(ctx context.Context, approvalID string, sent sentCard) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.load(ctx, approvalID)
	if err != nil {
		return err
	}
	return c.settings.SetSetting(ctx, cardPrefix+approvalID, string(domain.MustJSON(append(all, sent))))
}

func (c *cardStore) load(ctx context.Context, approvalID string) (cards []sentCard, err error) {
	v, err := c.settings.Setting(ctx, cardPrefix+approvalID)
	if errors.Is(err, store.ErrNotFound) || err == nil && v == "" {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(v), &cards)
	}
	return cards, err
}

func (c *cardStore) take(ctx context.Context, approvalID string) ([]sentCard, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cards, err := c.load(ctx, approvalID)
	if err == nil && len(cards) > 0 {
		err = c.settings.DeleteSetting(ctx, cardPrefix+approvalID)
	}
	return cards, err
}

func (s *Service) finishCards(ctx context.Context, ar domain.ApprovalRequest) {
	cards, err := s.cards.take(ctx, ar.ID)
	if err != nil {
		s.Log.Error("channels: approval cards not read", "approval", ar.ID, "err", err)
	}
	for _, sent := range cards {
		r, ok := s.get(sent.ChannelID)
		if !ok || r.chat() == nil {
			continue
		}
		c, err := r.chat().open(ctx, s, false)
		if err == nil {
			err = c.closeCard(ctx, sent.at(), s.cardOf(ctx, ar, r.chat().words()).closed(resultLine(ar)))
		}
		if err != nil {
			s.Log.Warn("channels: approval card not updated", "channel", r.ID, "err", err)
		}
	}
}

func (s *Service) sweepApprovalCards() {
	all, err := s.Store.SettingsWithPrefix(s.accepting, cardPrefix)
	if err != nil {
		s.Log.Error("channels: approval cards not read", "err", err)
		return
	}
	for k := range all {
		ar, err := s.Store.ApprovalRequest(s.accepting, strings.TrimPrefix(k, cardPrefix))
		switch {
		case errors.Is(err, store.ErrNotFound):
			_ = s.Store.DeleteSetting(s.accepting, k)
		case err == nil && ar.State != domain.ApprovalPending:
			s.inOrder(ar.ID, func(ctx context.Context) { s.finishCards(ctx, ar) })
		}
	}
}

const pressDone = "Done"

func (s *Service) pressed(ctx context.Context, id string, at place, data string, w chatWords) string {
	parts := strings.Split(data, ":")
	if len(parts) != 3 || parts[0] != "ap" {
		return ""
	}
	apID, act := parts[1], parts[2]
	ar, err := s.Store.ApprovalRequest(ctx, apID)
	if err != nil || ar.State != domain.ApprovalPending {
		if err == nil {
			s.inOrder(apID, func(ctx context.Context) { s.finishCards(ctx, ar) })
		}
		return "This request is no longer open."
	}
	cards, err := s.cards.load(ctx, apID)
	if err != nil || !slices.ContainsFunc(cards, func(c sentCard) bool { return c.is(id, at) }) {
		return "Acorn does not know this card yet. Press again, or answer in Acorn."
	}
	var decision string
	switch {
	case act == "o":
		decision = domain.DecisionAllowOnce
	case act == "a":
		decision = domain.DecisionAllowAlways
	case act == "d", act == "x":
		decision = domain.DecisionDeny
	case strings.HasPrefix(act, "q"):
		i, err := strconv.Atoi(act[1:])
		if err != nil || i < 0 || i >= len(ar.Options) {
			return ""
		}
		decision = ar.Options[i].ID
	default:
		return ""
	}
	if _, err := s.Approvals.Decide(ctx, apID, decision, "", w.name); err != nil {
		if errors.Is(err, approvals.ErrNotPending) {
			return "This request was already answered."
		}
		return "Could not answer: " + err.Error()
	}
	return pressDone
}

const notPassedOn = "I did not pass that on. Enter the secret in Acorn, not here. If your message held the secret, delete it from this chat."

func (s *Service) repliedToCard(ctx context.Context, id string, at place, text string, files func() ([]domain.AttachmentRef, []string), say func(string), w chatWords) bool {
	apID, card, err := s.findCard(ctx, id, at)
	if err != nil {
		say("Acorn could not take this message: " + err.Error())
		return true
	}
	if card.Secret {
		say(notPassedOn)
		return true
	}
	if !card.Question {
		return false
	}
	ar, err := s.Store.ApprovalRequest(ctx, apID)
	if err != nil || ar.State != domain.ApprovalPending {
		return false
	}
	atts, problems := files()
	if len(problems) > 0 {
		say("Not every file came through: " + strings.Join(problems, "; "))
	}
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		return len(problems) > 0
	}
	in := approvals.Answer{Decision: domain.DecisionAllowOnce, Note: text, Attachments: atts}
	if as := replyAnswers(ar.Questions, text); len(as) > 0 {
		in.Note, in.Answers = "", as
	}
	if _, err := s.Approvals.DecideWith(ctx, apID, in, w.name); err != nil {
		if !errors.Is(err, approvals.ErrNotPending) {
			s.Log.Warn("channels: reply to a question not taken", "approval", apID, "err", err)
		}
		return false
	}
	return true
}

func (s *Service) findCard(ctx context.Context, channelID string, at place) (id string, card sentCard, err error) {
	all, err := s.Store.SettingsWithPrefix(ctx, cardPrefix)
	if err != nil {
		return "", card, err
	}
	for k, v := range all {
		var cards []sentCard
		if json.Unmarshal([]byte(v), &cards) != nil {
			continue
		}
		if i := slices.IndexFunc(cards, func(c sentCard) bool { return c.is(channelID, at) }); i >= 0 {
			return strings.TrimPrefix(k, cardPrefix), cards[i], nil
		}
	}
	return "", card, nil
}

var (
	lineNumber  = regexp.MustCompile(`^\s*(\d+)\s*[.:)]\s*(\S.*)$`)
	onlyNumbers = regexp.MustCompile(`^\s*\d+(\s*(,|;|\+|&|and|\s)\s*\d+)*\s*$`)
	number      = regexp.MustCompile(`\d+`)
)

func replyAnswers(qs []domain.Question, text string) []domain.QuestionAnswer {
	if len(qs) == 0 {
		return nil
	}
	if len(qs) == 1 {
		return []domain.QuestionAnswer{readAnswer(qs[0], text)}
	}
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	numbered := map[int]string{}
	for _, l := range lines {
		if m := lineNumber.FindStringSubmatch(l); m != nil {
			if n, _ := strconv.Atoi(m[1]); n >= 1 && n <= len(qs) {
				numbered[n-1] = m[2]
			}
		}
	}
	if len(numbered) != len(lines) {
		if len(lines) != len(qs) {
			return nil
		}
		clear(numbered)
		for i, l := range lines {
			numbered[i] = l
		}
	}
	var out []domain.QuestionAnswer
	for i, q := range qs {
		if l, ok := numbered[i]; ok {
			out = append(out, readAnswer(q, l))
		}
	}
	return out
}

func readAnswer(q domain.Question, text string) domain.QuestionAnswer {
	a := domain.QuestionAnswer{QuestionID: q.ID}
	if onlyNumbers.MatchString(text) {
		for _, n := range number.FindAllString(text, -1) {
			i, err := strconv.Atoi(n)
			if err != nil || i < 1 || i > len(q.Options) {
				a.OptionIDs = nil
				break
			}
			if id := q.Options[i-1].ID; !slices.Contains(a.OptionIDs, id) {
				a.OptionIDs = append(a.OptionIDs, id)
			}
		}
	}
	if len(a.OptionIDs) == 0 || (len(a.OptionIDs) > 1 && !q.Multiple) {
		a.OptionIDs, a.Text = nil, strings.TrimSpace(text)
	}
	return a
}
