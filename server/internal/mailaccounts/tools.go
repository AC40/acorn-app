package mailaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

const (
	textPage   = 20_000
	fileLimit  = 25 << 20
	fileInline = 20_000
	maxMoved   = 100
	opTime     = 90 * time.Second
)

var (
	reads   = domain.ToolClass{Effect: domain.Reads}
	changes = domain.ToolClass{Effect: domain.Works}
	hides   = domain.ToolClass{Effect: domain.Hides}
	sends   = domain.ToolClass{Effect: domain.Sends, Asks: domain.Person}
)

func tool[T any](name, title, desc string, c domain.ToolClass, ans tools.Answer, sch json.RawMessage, fn func(ctx context.Context, call tools.Call, a T) (tools.Result, error)) tools.Tool {
	return tools.Bind(tools.Tool{Name: name, Kind: approvals.KindMail, Description: desc, InputSchema: sch, Title: title, Class: c, Answer: ans,
		Handler: tools.Handle(sayError, fn)})
}

func sayError(err error) string {
	if me, ok := errors.AsType[modelError](err); ok {
		return me.text
	}
	return plainError(err)
}

func (s *Service) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	mine, err := s.ForBot(ctx, botID)
	if err != nil || len(mine) == 0 {
		return nil, err
	}
	const (
		accountHelp = "Address of the account. Needed when you have more than one."
		idHelp      = "Mail id from mailbox_search or mailbox_read."
		reasonHelp  = "One short sentence for the user: why this mail."
		againHelp   = "Only when the user wants the same mail a second time."
		filesHelp   = "Files to attach: paths in your home folder or the shared folder, at most 10 files and 18 MB in all."
		bccHelp     = "Bcc addresses: they get the mail, and the others do not see it."
	)
	ts := []tools.Tool{
		tool("mailbox_accounts", "List mail accounts", "List the mail accounts the user gave you, with their folders, unread mail, and whether they are up to date.", reads, tools.Others, tools.Schema(tools.Props{}), s.toolAccounts),
		tool("mailbox_search", "Search mail", "Search the user's mail in all accounts you have, newest first: whole text, subject, people and names of attachments. Without words it lists the newest mail. Spam and the bin are left out. With accounts: true it lists instead the mail accounts the user gave you, with their folders and unread mail.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Words that must all be there. Use \"quotes\" for a phrase."), "account": tools.Str("Only this address (default: all you have)."), "from": tools.Str("Sender: a part of the name or address."),
				"to": tools.Str("Recipient: a part of the name or address."), "subject": tools.Str("Words of the subject."), "folder": tools.Str("Only this folder: inbox, sent, archive, drafts, or a name from accounts: true."),
				"since": tools.Str("Only from this day on, YYYY-MM-DD."), "before": tools.Str("Only before this day, YYYY-MM-DD."), "unread": tools.Flag("Only unread mail."), "attachments": tools.Flag("Only mail with attachments."),
				"older": tools.Flag("Also ask the mail server for mail that is older than what is kept here. Slower."), "limit": tools.Int("Default 20, at most 50."), "skip": tools.Int("Leave out this many, to get the next page.")}), s.toolSearch),
		tool("mailbox_read", "Read a mail", "Read one mail: people, text and attachments, and the other mails of the conversation. It stays unread for the user. With attachment it saves that attachment into your home folder instead and gives its path; a text file is also shown.", reads, tools.Others,
			tools.Schema(tools.Props{"id": tools.Str(idHelp), "offset": tools.Int("Start at this character of a long text (nextOffset of the last answer).")}, "id"), s.toolRead),
		tool("mailbox_attachment", "Save an attachment", "Save an attachment of a mail into your home folder and get its path. A text file is also shown.", reads, tools.Others,
			tools.Schema(tools.Props{"id": tools.Str(idHelp), "number": tools.Int("Number of the attachment, from mailbox_read.")}, "id", "number"), s.toolAttachment),
		tool("mailbox_draft", "Write a draft", "Put a draft into the drafts folder of an account. Nothing is sent. Use it when the user wants to finish or send the mail themselves.", changes, tools.Clean,
			tools.Schema(tools.Props{"account": tools.Str(accountHelp), "to": tools.List("Recipient addresses."), "cc": tools.List("Cc addresses."), "subject": tools.Str("Subject."), "text": tools.Str("The mail, plain text."),
				"files": tools.List(filesHelp), "bcc": tools.List(bccHelp),
				"answers": tools.Str("Id of the mail this draft answers."), "replaces": tools.Str("Id of an earlier draft that this one takes the place of; it goes to the bin. Its files and Bcc addresses stay when you leave out files and bcc.")}, "text"), s.toolDraft),
		tool("mailbox_send", "Send a mail", "Send a new mail from one of the accounts, in the user's name. The user sees the whole mail and must allow each one. Give a draft id to send that draft. To answer a mail, give answers and text, without to and subject: it goes to the sender in the same conversation (all: true answers everybody), and the old mail is not quoted.", sends, tools.Clean,
			tools.Schema(tools.Props{"account": tools.Str(accountHelp), "to": tools.List("Recipient addresses. Do not guess an address."), "cc": tools.List("Cc addresses."), "subject": tools.Str("Subject."), "text": tools.Str("The mail, plain text, with greeting and name as the user would write it."),
				"files": tools.List(filesHelp), "bcc": tools.List(bccHelp),
				"draft": tools.Str("Id of a draft to send with its files, in place of the other fields."), "reason": tools.Str(reasonHelp), "again": tools.Flag(againHelp)}), s.toolSend),
		tool("mailbox_reply", "Answer a mail", "Answer a mail from the account it came to. The user sees the whole answer and must allow it. The old mail is not quoted.", sends, tools.Clean,
			tools.Schema(tools.Props{"id": tools.Str(idHelp), "text": tools.Str("The answer, plain text."), "all": tools.Flag("Answer everybody who got the mail."), "cc": tools.List("More Cc addresses."),
				"files": tools.List(filesHelp), "bcc": tools.List(bccHelp),
				"reason": tools.Str(reasonHelp), "again": tools.Flag(againHelp)}, "id", "text"), s.toolReply),
		tool("mailbox_move", "Move mail", "Move mails of one account to another folder. Nothing is deleted for good: \"trash\" is the bin, where the user can take it out again.", hides, tools.Clean,
			tools.Schema(tools.Props{"ids": tools.List(idHelp), "to": tools.Str("archive, trash, junk, inbox, or the name of a folder (mailbox_search with accounts: true lists them).")}, "ids", "to"), s.toolMove),
		tool("mailbox_mark", "Mark mail", "Mark mails of one account as read or unread, or put a flag on them or take it off.", changes, tools.Clean,
			tools.Schema(tools.Props{"ids": tools.List(idHelp), "read": tools.Flag("true = read, false = unread."), "flagged": tools.Flag("true = with flag, false = without.")}, "ids"), s.toolMark),
	}
	ts = tools.Merge(ts, tools.Tool{Name: "mailbox_search"}, tools.Props{"accounts": tools.Flag("List the accounts and their folders instead of mail.")})
	ts = tools.Merge(ts, tools.Tool{Name: "mailbox_read"}, tools.Props{"attachment": tools.Int("Save this attachment: its number, from reading the mail."), "number": nil})
	return tools.Merge(ts, tools.Tool{Name: "mailbox_send"}, tools.Props{"answers": tools.Str("Id of the mail this one answers."), "id": nil, "text": tools.Str("The mail, plain text, with greeting and name as the user would write it."),
		"cc": tools.List("Cc addresses."), "all": tools.Flag("With answers: answer everybody who got the mail.")}), nil
}

func (s *Service) request(ctx context.Context, call tools.Call) approvals.Request {
	return approvals.RequestFor(call, s.Engine.TurnOf(ctx, call))
}

func (s *Service) allow(ctx context.Context, call tools.Call, r approvals.Request, accounts ...domain.MailAccount) error {
	if d := s.Approvals.Check(ctx, r); !d.Allowed {
		return modelError{d.Refused("nothing was done")}
	}
	_, err := s.stillOpen(context.WithoutCancel(ctx), call, "done", accounts...)
	return err
}

func (s *Service) mayRead(ctx context.Context, call tools.Call, accounts ...domain.MailAccount) error {
	return s.allow(ctx, call, s.request(ctx, call), accounts...)
}

func (s *Service) fromMail(ctx context.Context, call tools.Call, accounts []domain.MailAccount, text string) string {
	names := make([]string, len(accounts))
	for i, a := range accounts {
		names[i] = a.Address
	}
	label := "Mail of " + strings.Join(names, " and ")
	if len(names) > 2 {
		label = fmt.Sprintf("Mail of %d accounts", len(names))
	}
	return outside.Read(ctx, s.Approvals, outside.Source{Kind: "mail", Label: label, BotID: call.BotID, TurnID: s.Engine.TurnOf(ctx, call)}, text)
}
