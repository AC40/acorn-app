package channels

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// What an approval card says in Telegram, and how a reply answers it.

const noSecretsHere = "Do not send it here: Telegram keeps your messages."

func approvalText(botName string, r domain.ApprovalRequest, loc *time.Location) (text string, kb *tgKeyboard, textReply bool) {
	esc := html.EscapeString
	var b strings.Builder
	switch r.Kind {
	case approvals.KindQuestion:
		kb, textReply = questionText(&b, botName, r)
		b.WriteString(expiryText(r, loc))
		return b.String(), kb, textReply
	case approvals.KindSecretRequest:
		ask := r.SecretRequest
		if ask == nil {
			ask = &domain.SecretAsk{Name: r.Title}
		}
		fmt.Fprintf(&b, "🔑 <b>%s</b> needs the secret <code>%s</code>", esc(botName), esc(ask.Name))
		if ask.Label != "" && ask.Label != ask.Name {
			b.WriteString(" (" + esc(ask.Label) + ")")
		}
		b.WriteString(reasonText(r))
		b.WriteString("\n\nOpen Acorn to enter it. " + noSecretsHere)
		b.WriteString(expiryText(r, loc))
		return b.String(), &tgKeyboard{InlineKeyboard: [][]tgButton{{{Text: "Not now", CallbackData: "ap:" + r.ID + ":d"}}}}, false
	}
	if approvals.SendsText(r.Kind, r.Tool) {
		text, kb, _ = outgoingApproval(botName, r)
		return text + expiryText(r, loc), kb, false
	}
	cut := false // the card does not show all of it
	what := r.Summary
	if what == "" {
		what = r.Title
	}
	fmt.Fprintf(&b, "🔐 <b>%s</b> wants to %s", esc(botName), esc(what))
	b.WriteString(reasonText(r))
	if p := domain.Deref(r.Preview); p != "" && !strings.Contains(what, p) {
		fmt.Fprintf(&b, "\n<pre>%s</pre>", esc(domain.Truncate(p, cardRunes)))
		cut = utf8.RuneCountInString(p) > cardRunes
	}
	if approvals.IsEmailTool(r.Server, r.Tool) {
		if body := emailPreview(r.Input); body != "" {
			fmt.Fprintf(&b, "\n<blockquote expandable>%s</blockquote>", esc(domain.Truncate(body, 2000)))
			cut = cut || utf8.RuneCountInString(body) > 2000
		}
	}
	for _, w := range r.Warnings {
		b.WriteString("\n⚠️ " + esc(w.Text))
	}
	deny := []tgButton{{Text: "Deny", CallbackData: "ap:" + r.ID + ":d"}}
	if cut {
		// Nobody can allow what they have not seen.
		b.WriteString("\n\nThis is longer than what fits here. Open Acorn to read all of it and to allow it.")
		b.WriteString(expiryText(r, loc))
		return b.String(), &tgKeyboard{InlineKeyboard: [][]tgButton{deny}}, false
	}
	first := []tgButton{{Text: "Allow once", CallbackData: "ap:" + r.ID + ":o"}}
	// "Always" only when it can make a rule, and with what the rule covers.
	if len(r.RuleChoices) > 0 {
		c := r.RuleChoices[0]
		b.WriteString("\n\n<i>“Always allow” covers: " + esc(c.Title) + ", for " + esc(botName) + ".</i>")
		first = append(first, tgButton{Text: "Always allow", CallbackData: "ap:" + r.ID + ":a"})
	}
	b.WriteString(expiryText(r, loc))
	return b.String(), &tgKeyboard{InlineKeyboard: [][]tgButton{first, deny}}, false
}

// cardRunes is how much of a command a card shows.
const cardRunes = 1500

func reasonText(r domain.ApprovalRequest) string {
	if r.Reason == "" {
		return ""
	}
	return "\n<i>“" + html.EscapeString(r.Reason) + "”</i>"
}

func expiryText(r domain.ApprovalRequest, loc *time.Location) string {
	if r.ExpiresAt == nil {
		return ""
	}
	format := "15:04"
	if r.ExpiresAt.Sub(r.CreatedAt) > 12*time.Hour {
		format = "Mon 15:04"
	}
	return "\n<i>Open until " + r.ExpiresAt.In(loc).Format(format) + ".</i>"
}

func questionText(b *strings.Builder, botName string, r domain.ApprovalRequest) (kb *tgKeyboard, textReply bool) {
	esc := html.EscapeString
	kb = &tgKeyboard{}
	if len(r.Questions) > 0 {
		// Buttons answer one question with one option; the rest is a reply.
		fmt.Fprintf(b, "❓ <b>%s</b> asks:", esc(botName))
		many := len(r.Questions) > 1
		for i, q := range r.Questions {
			b.WriteString("\n")
			if many {
				fmt.Fprintf(b, "\n<b>%d.</b> ", i+1)
			}
			b.WriteString(esc(q.Text))
			for j, o := range q.Options {
				fmt.Fprintf(b, "\n   %d) %s", j+1, esc(o.Name))
			}
			if q.Multiple {
				b.WriteString("\n   <i>Several are possible.</i>")
			}
		}
		hint := "Reply to this message with the numbers (for example 1, 3) or your own words."
		if many {
			hint = "Reply to this message with one line for each question: the numbers or your own words."
		}
		b.WriteString("\n\n<i>" + hint + "</i>")
		textReply = true
	} else {
		fmt.Fprintf(b, "❓ <b>%s</b> asks:\n%s", esc(botName), esc(r.Title))
		var row []tgButton
		for i, o := range r.Options {
			if o.Kind == "text" {
				textReply = true
				continue
			}
			row = append(row, tgButton{Text: o.Name, CallbackData: fmt.Sprintf("ap:%s:q%d", r.ID, i)})
			if len(row) == 2 {
				kb.InlineKeyboard = append(kb.InlineKeyboard, row)
				row = nil
			}
		}
		if len(row) > 0 {
			kb.InlineKeyboard = append(kb.InlineKeyboard, row)
		}
		if textReply {
			b.WriteString("\n\n<i>Reply to this message to answer.</i>")
		}
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, []tgButton{{Text: "Dismiss", CallbackData: "ap:" + r.ID + ":x"}})
	return kb, textReply
}

// resultLine says how an approval ended.
func resultLine(r domain.ApprovalRequest) string {
	esc := html.EscapeString
	answer := domain.Truncate(domain.Deref(r.Answer), 500)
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
			return "✅ Answered: " + esc(answer)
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
			line += ": " + esc(answer)
		}
		return line
	case domain.ApprovalExpired:
		return "⌛ Expired"
	case domain.ApprovalCancelled:
		return "Cancelled"
	}
	return ""
}

// answerCard takes a reply to a card. It reports whether the message was
// for a card, and so must not go to the bot.
func (s *Service) answerCard(ctx context.Context, id string, c *tgClient, chat int64, m *tgMessage, text string) bool {
	refuse := func() bool {
		_, _ = c.sendMessage(ctx, chat, "I did not pass that on. Enter the secret in Acorn, not here. If your message held the secret, delete it from this chat.", false, nil, 0)
		return true
	}
	if strings.Contains(m.ReplyToMessage.Text, noSecretsHere) {
		return refuse() // also when the card has ended
	}
	all, err := s.Store.SettingsWithPrefix(ctx, cardPrefix)
	if err != nil {
		return false
	}
	for k, v := range all {
		var cards []approvalCard
		if jsonUnmarshal(v, &cards) != nil {
			continue
		}
		for _, card := range cards {
			if card.ChannelID != id || card.ChatID != chat || card.MessageID != m.ReplyToMessage.MessageID {
				continue
			}
			if card.Secret {
				// Most likely the secret itself: it must not reach the bot.
				return refuse()
			}
			if !card.Question {
				return false
			}
			apID := strings.TrimPrefix(k, cardPrefix)
			ar, err := s.Store.ApprovalRequest(ctx, apID)
			if err != nil {
				return false
			}
			in := approvals.Answer{Decision: domain.DecisionAllowOnce, Note: text}
			if as := replyAnswers(ar.Questions, text); len(as) > 0 {
				in.Note, in.Answers = "", as
			}
			if _, err := s.Approvals.DecideWith(ctx, apID, in, "Telegram"); err != nil {
				if !errors.Is(err, approvals.ErrNotPending) {
					s.Log.Warn("channels: reply to a question not taken", "channel", id, "err", err)
				}
				return false
			}
			return true
		}
	}
	return false
}

var (
	lineNumber  = regexp.MustCompile(`^\s*(\d+)\s*[.:)]\s*(\S.*)$`)
	onlyNumbers = regexp.MustCompile(`^\s*\d+(\s*(,|;|\+|&|and|\s)\s*\d+)*\s*$`)
	number      = regexp.MustCompile(`\d+`)
)

// replyAnswers reads a reply as answers to the questions of a card. nil
// means that it does not fit the questions; it then counts as free text.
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
	// Every line has its question's number, or there is a line for each.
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
