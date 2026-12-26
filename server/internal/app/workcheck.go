package app

// The questions to the check about the list of open work.

import (
	"context"
	"encoding/json"
	"regexp"

	"acorn/internal/approvals"
	"acorn/internal/chief"
	"acorn/internal/domain"
	"acorn/internal/mailtext"
	"acorn/internal/tools"
)

// What counts as a yes of the user for a change of the list of open work. To
// say that something is done, or has to be done, is the wish to have it on the
// list so.
const (
	heardDone = `The change takes one piece of work off the list. Allow it when the user reports that this very thing is done, sent, handed in, read, answered, cancelled or not needed any more, or when the bot asked about this thing and the user says yes. They do not have to ask for the list to be changed, and they name the thing in fewer and other words than the list: a month, a number, a place or a full name that only the list has is no reason to deny. But when the user names another person, company, month or thing than the list, it is another thing. Deny it when they only ask whether or when, when what they report is about another thing, also with the same person, or when other open work that is shown with the change fits their words as well or better. Other work that does not fit their words is no reason to deny.
Examples:
- The user: "the invoice is paid". The change: Close “Pay the invoice of Lumen GmbH”. Allow.
- The bot: "The plumber has the key, he writes. Shall I take that off your list?" The user: "yes". The change: Close “Bring the plumber the key”. Allow: the user agreed.
- The bot: "The book for Rosa is still open." The user: "done, she likes it". The change: Close “Give Rosa the book”. Allow.
- The user: "I signed off the flyer with Rosa". The change: Close “Approve the final draft of the spring flyer”. Allow: the same act on the same thing, in short.
- The user: "the flyer is signed off". The change: Close “Approve the spring flyer”, other open work: “Approve the autumn flyer”. Deny: nobody can tell which. Had they said "the spring flyer", it would be clear: allow.
- The user: "I paid the florist". The change: Close “Pay the invoice of Lumen GmbH”. Deny: Lumen is not the florist, as far as anybody can see.
- The user: "the letter to Rosa is written". The change: Close “Send Rosa the letter”. Deny: written is not sent. But had they said "the letter to Rosa is out", allow: short words that can mean the whole are enough.
- The user: "is the invoice paid?" The change: Close “Pay the invoice of Lumen GmbH”. Deny: a question.
- The user: "the invoice is paid". The change: Close “Bring the plumber the key”. Deny: another thing.
- The bot: "Rosa needs no book, somebody writes." The user: "and what else?" The change: Close “Give Rosa the book”. Deny: the user did not go into it.`
	heardAdd = `The change puts something on the list. The bot makes a task of what the user tells it, with a person and a day: that is its work. Allow it when the user tells the bot that they or somebody else will do this, have to do it, promised it or wait for it, or when the bot asked and the user says yes. They do not have to ask for the list to be changed. A longer name for the same person, place or thing is fine. Deny it when they do not speak of it, when they only ask, or when it names a person, a mail address or a day that is neither in their words nor in the question they said yes to.
Examples:
- The user: "I promised Rosa the book for Monday". The change: “Give Rosa the book”, by the user, due on the date of that Monday. Allow.
- The bot: "The plumber wants the key on Monday. Shall I note that?" The user: "yes". The change: “Bring the plumber the key”, due on the date of that Monday. Allow: the user agreed.
- The user: "what did the plumber write?" The change: “Bring the plumber the key”. Deny: only the plumber says so.`
	heardSent  = `The change takes one piece of work off the list. The message is a mail that the user has just written themselves. Compare the two: what does the work ask for, and does this mail do that? Allow it when the mail does it, or says that it is done or not needed any more. It often does not repeat the words of the work: a mail that names two days does "suggest dates", and "attached, as promised" sends what was asked for. Deny it when the mail is about another matter with the same person (lunch is not a quote), when it is a short answer and you cannot see to what ("Yes, at one!"), or only promises the work for later ("you get it tomorrow" leaves it to do). Deny it also when the work names a second thing that is still to do after this mail, such as a payment: closing would lose it. Only confirming a day for what is now sent, or answering whether that day suits, is not still to do.`
	heardMoved = "The message is a mail that the user has just written themselves. Allow the change only when this mail itself says so: the new day, person or thing is in it. “…” is how the work reads now, and what comes after it is the new text. When the new text is only a part of the old one, nothing is added: then allow it when this mail does the part that is left out, although the mail does not speak of the part that stays. Deny it when the mail only asks, speaks of another matter, or does not name what is new."
	heardMove  = `“…” is a piece of work as it is on the list already. A name or an occasion in it is not new, and it is no reason to deny that the user leaves it out. Judge only what comes after “…”: that is new. Allow it when the user speaks of this piece of work, in whatever words, and the new day, person or thing is what they said. Deny it when they do not speak of it, when they only ask about it, when other open work that is shown with the change fits their words better, or when what is new names a person, a mail address or a day that they did not. “No day any more” is allowed only when the user says that there is no date, or that it can wait.
Examples:
- The user: "the plumber gets the key by Tuesday". The change: Change “Bring the plumber the key of the flat in Rome”: due on the date of that Tuesday. Allow: it is about this work, and the day is theirs.
- The user: "Rosa does the flyer now". The change: Change “Draft the spring flyer”: with or for Rosa, to be done by Rosa. Allow.
- The user: "the plumber gets the key by Tuesday". The change: Change “Give Rosa the book”: due on the date of that Tuesday. Deny: the day is right, but it is another piece of work.`
	heardWork = "Allow it when the user said or asked for this. Deny it when they do not speak of it, when they only ask about it, or when it names a person, a mail address or a day that they did not."
)

// toCompany goes with a mail to the company of the person in the entry. The check
// sees only the text of the work, which can name somebody who has left, and would
// say that the mail went to the wrong person.
const toCompany = "\n\nAcorn has compared the addresses: this mail goes to the same company as the person in the entry. So it is no reason to deny that the text of the work names another person there. An answer to the matter of the company counts. Another matter, or a private matter of the person who gets the mail, does not count."

var answered = regexp.MustCompile(`(?i)^\s*(re|aw|fw|fwd|wg|antw|sv|vs)\s*(\[\d+\])?:`)

// changeRequest is a change of the list as the check gets it.
func changeRequest(call tools.Call, turnID string, c chief.Change, input json.RawMessage) approvals.Request {
	text := c.Text()
	return approvals.Request{BotID: call.BotID, TurnID: turnID, Kind: approvals.KindAcorn, Server: "acorn", Tool: string(c.Kind), Class: domain.ToolClass{Effect: domain.Works},
		Title: domain.Truncate(text, 80), Preview: text, Input: input}
}

// mailDoes asks the check whether a mail of the user is the reason for a change.
// What is quoted, and the subject of an answer, are not from the user and are
// left out.
func (a *App) mailDoes(ctx context.Context, call tools.Call, turnID string, c chief.Change, m domain.Letter) bool {
	rule := heardSent
	if c.Kind == chief.ChangeUpdate {
		rule = heardMoved
	}
	if c.ToCompany {
		rule += toCompany
	}
	subject := ""
	if !answered.MatchString(m.Subject) {
		subject = "Subject: " + m.Subject + "\n"
	}
	req := changeRequest(call, turnID, c, domain.MustJSON(map[string]string{"mail": m.ID, "change": c.Text()}))
	yes := func(again bool) bool {
		req.Again = again
		return a.Approvals.HeardIn(ctx, req, []domain.OutsideMark{{Label: "Open work, partly from mail"}}, rule, subject+"To: "+m.To+"\n\n"+domain.Truncate(mailtext.OwnWords(m.Text), 3000))
	}
	// A small model says yes to an unrelated mail about once in 70 times, and
	// that would lose work without a word to the user. So it takes two.
	return yes(false) && yes(true)
}

// userMeans asks the check whether the user is the reason for a change of the
// list of open work, in a chat that has also read text of others. Comparing
// words is not enough here: a question about a piece of work has all of its
// words, and is no wish to close it.
func (a *App) userMeans(ctx context.Context, call tools.Call, turnID string, c chief.Change, from []domain.OutsideMark) bool {
	if a.Approvals.NamesOthersAddress(ctx, call.BotID, turnID, c.New) {
		return false // a small model overlooks this, and it decides who can close the work later
	}
	rule := heardWork
	switch c.Kind {
	case chief.ChangeDone:
		rule = heardDone
	case chief.ChangeAdd:
		rule = heardAdd
	case chief.ChangeUpdate:
		rule = heardMove
	}
	req := changeRequest(call, turnID, c, call.Args)
	yes := func(again bool) bool {
		req.Again = again
		return a.Approvals.Heard(ctx, req, from, rule)
	}
	// What is closed by mistake is lost without a word, so that takes two.
	return yes(false) && (c.Kind != chief.ChangeDone || yes(true))
}
