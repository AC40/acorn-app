package channels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/mailaccounts"
	"acorn/internal/mailbox"
	"acorn/internal/mailtext"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// accountMailbox is the setup and state of an email channel on a mail account.
type accountMailbox struct {
	MailAccountID string `json:"mailAccountId,omitempty"`
	// Cursor is how far the folder was read.
	Cursor mailbox.Cursor `json:"cursor,omitzero"`
	// UnmovedMails are mails that still have to go to the bot's folder.
	UnmovedMails []mailNumber `json:"unmovedMails,omitempty"`
}

// mailNumber is the number of a mail in its folder, in one numbering of the
// server.
type mailNumber struct {
	Validity uint32 `json:"validity"`
	UID      uint32 `json:"uid"`
}

const accountGone = "The mail account of this channel was removed. Choose another one."

// answersTo is the address for answers to a mail of the bot when it is not the
// sender. The mail goes out from the account itself: most servers refuse, or
// quietly change, a sender that is only an alias.
func (e *emailConfig) answersTo() string {
	if e.Provider != ProviderAccount || e.MatchAll {
		return ""
	}
	i := slices.IndexFunc(e.BotAddresses, func(a string) bool { return !strings.ContainsAny(a, "*?") })
	if i < 0 || e.BotAddresses[i] == e.FromAddress {
		return ""
	}
	return e.BotAddresses[i]
}

func (s *Service) checkMailAccount(ctx context.Context, e *emailConfig, in *EmailInput, old emailConfig) (setup, error) {
	if e.MailAccountID == "" {
		return setup{}, httpx.Invalid("Choose a mail account.", "You can add one in Settings › Connections.")
	}
	a, err := s.Store.MailAccount(ctx, e.MailAccountID)
	if errors.Is(err, store.ErrNotFound) {
		return setup{}, httpx.Invalid("This mail account does not exist.", "Choose another one, or add it in Settings › Connections.")
	}
	if err != nil {
		return setup{}, err
	}
	if e.otherMailbox(old) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		switch _, err := s.Mail.ChannelFolder(ctx, a.ID, e.WatchFolder, false); {
		case errors.Is(err, mailbox.ErrSignIn):
			return setup{}, httpx.Invalid("The mail server does not accept the password of "+a.Address+".", "Enter it again in Settings › Connections.")
		case err != nil:
			return setup{}, httpx.Invalid("Acorn could not open the folder: "+err.Error()+".", "Check the name of the folder, and that "+a.Address+" works in Settings › Connections.")
		}
	}
	return setup{apply: func(r *record) {
		e := r.Email
		e.merge(in)
		e.AccountAddress = strings.ToLower(a.Address)
		e.FromAddress, e.OwnAddrs = e.AccountAddress, []string{e.AccountAddress}
	}}, nil
}

// MailArrived makes the channels of a mail account look at once.
func (s *Service) MailArrived(accountID string) {
	for _, r := range s.all() {
		if r.Enabled && r.Email != nil && r.Email.MailAccountID == accountID {
			s.kick(r.ID)
		}
	}
}

// pollAccount delivers what came into the folder since the last look. Mail
// that was there before the channel is left alone.
func (s *Service) pollAccount(ctx context.Context, r record) error {
	e := r.Email
	accounts, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return err
	}
	var own []string
	for _, a := range accounts {
		own = append(own, strings.ToLower(a.Address))
	}
	if !slices.ContainsFunc(accounts, func(a domain.MailAccount) bool { return a.ID == e.MailAccountID }) {
		return errors.New(accountGone)
	}
	folder, err := s.Mail.ChannelFolder(ctx, e.MailAccountID, e.WatchFolder, false)
	if err != nil {
		return err
	}
	cur := e.Cursor
	// What does not keep the mail from the bot.
	trouble := s.moveFromAccount(ctx, r.ID, folder)
	for range 20 {
		list, next, err := s.Mail.ChannelNew(ctx, e.MailAccountID, folder, cur)
		if err != nil {
			return err
		}
		for _, m := range list {
			if err := s.accountMail(ctx, r.ID, m, folder, next.Validity, own); errors.Is(err, errNotMoved) {
				trouble = err
			} else if err != nil {
				return err
			}
		}
		// The time alone is written now and then; it matters only when the
		// server numbers the folder anew, and Seen knows what came twice.
		if !e.Primed || next.LastUID != cur.LastUID || next.Validity != cur.Validity || next.Checked.Sub(e.Cursor.Checked) > time.Hour {
			if _, err := s.update(ctx, r.ID, !e.Primed, func(r *record) bool {
				r.Email.Primed, r.Email.Cursor = true, next
				return true
			}); err != nil {
				return err
			}
		}
		cur = next
		if len(list) == 0 {
			break
		}
	}
	return trouble
}

var errNotMoved = errors.New("a mail could not be moved")

// accountMail delivers one mail when it is for the bot. A mail that is not for
// the bot, or that the bot sent itself, stays as it is.
func (s *Service) accountMail(ctx context.Context, id string, m mailbox.Message, folder string, validity uint32, own []string) error {
	r, ok := s.get(id)
	if !ok {
		return store.ErrNotFound
	}
	e := r.Email
	if slices.Contains(e.Seen, m.Key) {
		return nil
	}
	if !e.MatchAll && !anyMatches(plainAddrs(slices.Concat(m.To, m.Cc, m.Delivered)), e.BotAddresses) {
		return nil
	}
	if ours, err := s.Store.IsOutgoingMail(ctx, m.MessageID); err != nil || ours && m.MessageID != "" {
		return err
	}
	from, skip := "somebody", ""
	if len(m.From) == 1 {
		from = plainAddrs(m.From)[0]
	}
	mine := slices.Contains(own, from)
	switch {
	case len(m.From) != 1 || !strings.Contains(from, "@"):
		skip = skipSenders
	case m.Forged:
		skip = skipForged
	case len(e.AllowedSenders) == 0 && !mine, len(e.AllowedSenders) > 0 && !matchesAddress(from, e.AllowedSenders):
		skip = skipSender
	case m.AutoReply:
		skip = skipAuto
	}
	if skip == "" {
		if err := s.deliverAccountMail(ctx, r, m, folder, validity, mine); err != nil {
			return err
		}
	}
	if err := s.handled(ctx, id, m.Key, from, skip, func(e *emailConfig) { e.UnmovedMails = append(e.UnmovedMails, mailNumber{validity, m.UID}) }); err != nil {
		return err
	}
	return s.moveFromAccount(ctx, id, folder)
}

// moveFromAccount moves what was handled to the bot's folder.
func (s *Service) moveFromAccount(ctx context.Context, id, folder string) error {
	to := ""
	return moveMails(ctx, s, id, func(e *emailConfig) *[]mailNumber { return &e.UnmovedMails }, func(e *emailConfig, m mailNumber) (err error) {
		if to == "" {
			to, err = s.Mail.ChannelFolder(ctx, e.MailAccountID, e.Folder, true)
		}
		if err == nil {
			err = s.Mail.ChannelMove(ctx, e.MailAccountID, folder, m.Validity, m.UID, to)
		}
		if err != nil && !errors.Is(err, mailaccounts.ErrMoved) { // that one is not there any more: nothing to do
			return fmt.Errorf("%w to %q: %w", errNotMoved, e.Folder, err)
		}
		return nil
	})
}

// plainAddrs takes the addresses out of "Anna <anna@example.com>", lowercase.
func plainAddrs(l []string) []string {
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = strings.ToLower(mailbox.AddressOf(v))
	}
	return out
}

func (s *Service) deliverAccountMail(ctx context.Context, r record, m mailbox.Message, folder string, validity uint32, mine bool) error {
	content := mailContent{text: mailtext.TrimQuoted(m.Text), cut: m.Cut}
	var files []mailFile
	for _, f := range m.Files {
		if !f.Inline {
			files = append(files, mailFile{name: f.Name, mimeType: f.Type, load: func(limit int64) ([]byte, error) {
				return s.Mail.ChannelFile(ctx, r.Email.MailAccountID, folder, validity, m.UID, f, int(limit))
			}})
		}
	}
	if err := s.takeFiles(ctx, &content, files); err != nil {
		return err
	}
	src := &domain.MessageSource{Kind: domain.SourceEmail, ChannelID: r.ID, Ref: m.Key, From: m.From[0], FromAddress: plainAddrs(m.From)[0],
		To: strings.Join(m.To, ", "), Cc: strings.Join(m.Cc, ", "), Subject: m.Subject}
	if m.MessageID != "" {
		src.MessageID = "<" + m.MessageID + ">"
	}
	if d := m.Date.UTC(); !m.Date.IsZero() {
		src.Date = &d
	}
	// Whose address stands on a mail proves nothing. Only a mail that lies in
	// the user's own sent folder counts as their word.
	src.FromUser = mine && s.Mail.WroteThis(ctx, m)
	return s.deliverMail(ctx, r.BotID, content, src)
}

// sendFromAccount asks the user, sends the mail that they allowed through the
// mail account, and tells the bot how it went. src is the mail it answers.
func (s *Service) sendFromAccount(ctx context.Context, call tools.Call, r record, title, reason string, m approvals.Email, src *domain.MessageSource) tools.Result {
	m.ReplyTo = r.Email.answersTo()
	var to *mailaccounts.ChannelAnswer
	if src != nil {
		to = &mailaccounts.ChannelAnswer{MessageID: strings.Trim(src.MessageID, "<> "), Folders: []string{r.Email.WatchFolder, r.Email.Folder}}
	}
	letter, err := s.Mail.ChannelLetter(ctx, r.Email.MailAccountID, m, to)
	if err != nil {
		return tools.Error(err.Error())
	}
	a, why := s.approve(ctx, call, title, reason, letter.Mail(), letter.Notes())
	if why != "" {
		return tools.Text(why)
	}
	// The user may have taken an hour, and changed the channel meanwhile.
	now, ok := s.get(r.ID)
	if !ok || !now.Enabled || now.Email.MailAccountID != r.Email.MailAccountID {
		return tools.Error(changedMeanwhile)
	}
	text, err := s.Mail.ChannelSend(ctx, call.BotID, letter, a.mail, a.asked)
	if err != nil {
		return tools.Error(err.Error())
	}
	return tools.Text(text + a.changed)
}
