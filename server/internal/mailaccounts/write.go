package mailaccounts

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/tools"
)

func cleanAddresses(to, cc []string) (a, b []string, err error) {
	if a, err = approvals.CleanAddresses(to); err != nil {
		return nil, nil, modelError{plainError(err)}
	}
	if b, err = approvals.CleanAddresses(cc); err != nil {
		return nil, nil, modelError{plainError(err)}
	}
	return a, slices.DeleteFunc(b, func(x string) bool { return slices.Contains(a, x) }), nil
}

func draftOf(m storedMail) bool {
	return slices.ContainsFunc(m.Places, func(p place) bool { return p.Role == mailbox.RoleDrafts })
}

func (s *Service) toolSend(ctx context.Context, call tools.Call, a struct {
	Account, Subject, Text, Draft, Reason string
	To, Cc                                []string
	Again                                 bool
	extras
}) (tools.Result, error) {
	l := letter{reason: a.Reason, again: a.Again}
	if a.Draft != "" {
		if a.Text != "" || a.Subject != "" || len(a.To)+len(a.Cc) > 0 || a.any() {
			return tools.Result{}, errorf("Give a draft or the text, not both. To change the draft first, use mailbox_draft with replaces.")
		}
		m, acc, err := s.mail(ctx, call, a.Draft)
		if err != nil {
			return tools.Result{}, err
		}
		if !draftOf(m) {
			return tools.Result{}, errorf("This mail is not a draft.")
		}
		if m.Cut {
			return tools.Result{}, errorf("This draft is too long to send from here. The user can send it in their mail program.")
		}
		l.account, l.draft = acc, &m
		if l.mail.To, l.mail.Cc, err = cleanAddresses(m.To, m.Cc); err != nil {
			return tools.Result{}, err
		}
		l.mail.Subject, l.mail.Text = m.Subject, m.Text
		bcc, files, err := s.draftExtras(ctx, acc.ID, m)
		if err != nil {
			return tools.Result{}, err
		}
		l.mail.Files, l.mail.Bcc = files, hiddenOnly(bcc, l.mail.To, l.mail.Cc)
		if m.InReplyTo != "" { // keeps the thread of the draft
			l.answers = s.answered(ctx, m)
		}
	} else {
		acc, err := s.account(ctx, call, a.Account)
		if err != nil {
			return tools.Result{}, err
		}
		l.account = acc
		if l.mail.To, l.mail.Cc, err = cleanAddresses(a.To, a.Cc); err != nil {
			return tools.Result{}, err
		}
		l.mail.Subject, l.mail.Text = a.Subject, a.Text
		if l.mail.Bcc, err = cleanBcc(a.Bcc, l.mail.To, l.mail.Cc); err != nil {
			return tools.Result{}, err
		}
		if l.mail.Files, err = s.attach(ctx, call, a.Files); err != nil {
			return tools.Result{}, err
		}
	}
	l.title = "Send a mail to " + domain.Truncate(strings.Join(l.mail.To, ", "), 120)
	return s.send(ctx, call, l)
}

// answered is the mail that a draft answers. When it is not here, only what
// the draft says about it is known.
func (s *Service) answered(ctx context.Context, m storedMail) *storedMail {
	if l, err := s.copy.byMessageID(ctx, m.Account, m.InReplyTo); err == nil && len(l) > 0 {
		return &l[0]
	}
	refs := m.Refs
	if n := len(refs); n > 0 && refs[n-1] == m.InReplyTo {
		refs = refs[:n-1]
	}
	return &storedMail{Account: m.Account, MessageID: m.InReplyTo, Refs: refs}
}

// answerTo works out who gets an answer.
func answerTo(m storedMail, acc domain.MailAccount, all bool) (to, cc []string) {
	own := func(x string) bool {
		return strings.EqualFold(x, acc.Address) || strings.EqualFold(x, acc.User)
	}
	plain := func(l []string) (out []string) {
		for _, x := range l {
			if v := strings.ToLower(mailbox.AddressOf(x)); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	from := plain(m.From)
	if len(from) > 0 && own(from[0]) { // the user goes on with their own mail
		to = plain(m.To)
		if all {
			cc = plain(m.Cc)
		}
	} else {
		if to = plain(m.ReplyTo); len(to) == 0 {
			to = from
		}
		if all {
			cc = slices.DeleteFunc(plain(slices.Concat(m.To, m.Cc)), own)
		}
	}
	return to, slices.DeleteFunc(cc, func(x string) bool { return slices.Contains(to, x) })
}

func reSubject(s string) string {
	s = oneLine(s)
	low := strings.ToLower(s)
	for _, p := range []string{"re:", "aw:", "sv:", "antw:"} {
		if strings.HasPrefix(low, p) {
			return s
		}
	}
	return strings.TrimSpace("Re: " + s)
}

func (s *Service) toolReply(ctx context.Context, call tools.Call, a struct {
	ID, Text, Reason string
	All, Again       bool
	Cc               []string
	extras
}) (tools.Result, error) {
	m, acc, err := s.mail(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	if draftOf(m) {
		return tools.Result{}, errorf("This is a draft. Send it with mailbox_send and draft.")
	}
	l := letter{account: acc, reason: a.Reason, again: a.Again, answers: &m}
	l.mail.To, l.mail.Cc = answerTo(m, acc, a.All)
	if len(l.mail.To) == 0 {
		return tools.Result{}, errorf("This mail has no address to answer to.")
	}
	more, err := approvals.CleanAddresses(a.Cc)
	if err != nil {
		return tools.Result{}, modelError{plainError(err)}
	}
	for _, x := range more {
		if !slices.Contains(l.mail.To, x) && !slices.Contains(l.mail.Cc, x) {
			l.mail.Cc = append(l.mail.Cc, x)
		}
	}
	l.mail.Subject, l.mail.Text = reSubject(m.Subject), a.Text
	if l.mail.Bcc, err = cleanBcc(a.Bcc, l.mail.To, l.mail.Cc); err != nil {
		return tools.Result{}, err
	}
	if l.mail.Files, err = s.attach(ctx, call, a.Files); err != nil {
		return tools.Result{}, err
	}
	if different(m) {
		l.notes = append(l.notes, domain.ApprovalWarning{Kind: domain.WarnLeaves,
			Text: "The answer goes to " + strings.Join(l.mail.To, ", ") + ", but the mail came from " + domain.Truncate(strings.Join(m.From, ", "), 120)})
	}
	l.title = "Answer to " + domain.Truncate(strings.Join(l.mail.To, ", "), 120)
	return s.send(ctx, call, l)
}

type draftArgs struct {
	Account, Subject, Text, Answers, Replaces string
	To, Cc                                    []string
	extras
}

func (s *Service) toolDraft(ctx context.Context, call tools.Call, a draftArgs) (tools.Result, error) {
	acc, o, old, err := s.newDraft(ctx, call, a)
	if err != nil {
		return tools.Result{}, err
	}
	files, err := s.moreOfDraft(ctx, call, a, acc.ID, &o, old)
	if err != nil {
		return tools.Result{}, err
	}
	defer s.dropCopies(files)
	if _, err := mailbox.Compose(o); err != nil { // the files come after the yes
		return tools.Result{}, modelError{plainError(err)}
	}
	show := approvals.Email{From: acc.Address, To: o.To, Cc: o.Cc, Bcc: o.Bcc, Subject: o.Subject, Text: o.Text, Files: files}
	title := "Write a draft in " + acc.Address
	if old != nil {
		title = "Replace a draft in " + acc.Address
	}
	r := s.request(ctx, call)
	r.Title, r.Preview, r.Input = title, complete(show), domain.MustJSON(show)
	if err := s.allow(ctx, call, r, acc); err != nil {
		return tools.Result{}, err
	}
	if o.Files, err = s.attachments(ctx, files); err != nil {
		return tools.Result{}, errorf("%s No draft was made.", err)
	}
	raw, err := mailbox.Compose(o)
	if err != nil {
		return tools.Result{}, modelError{plainError(err)}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute+moreTime(raw))
	defer cancel()
	id, err := s.storeDraft(ctx, acc.ID, raw, o.MessageID)
	if err != nil {
		return tools.Result{}, err
	}
	text := "The draft is in the drafts folder of " + acc.Address + withFiles(files) + "."
	if id != "" {
		text += " Its id is " + id + "."
	}
	if old != nil {
		if out, err := s.moveMails(ctx, acc.ID, []storedMail{*old}, mailbox.RoleTrash); err != nil || out.n == 0 {
			text += " The old draft could not be moved to the bin; there may be two now."
		} else {
			text += " The old one is in the bin."
		}
	}
	return tools.Text(text), nil
}

// newDraft works out the account and the mail of a draft. old is the draft
// that it takes the place of, or nil.
func (s *Service) newDraft(ctx context.Context, call tools.Call, a draftArgs) (acc domain.MailAccount, o mailbox.Outgoing, old *storedMail, err error) {
	fail := func(err error) (domain.MailAccount, mailbox.Outgoing, *storedMail, error) { return acc, o, nil, err }
	if strings.TrimSpace(a.Text) == "" {
		return fail(errorf("text is empty."))
	}
	if len([]rune(a.Text)) > maxOutText {
		return fail(errorf("The text is too long: %d characters at most.", maxOutText))
	}
	acc, answers, old, err := s.draftAccount(ctx, call, a)
	if err != nil {
		return fail(err)
	}
	if old != nil && !draftOf(*old) {
		return fail(errorf("The mail in replaces is not a draft."))
	}
	if answers == nil && old != nil && old.InReplyTo != "" {
		answers = s.answered(ctx, *old)
	}
	o = mailbox.Outgoing{Subject: a.Subject, Text: a.Text, MessageID: mailbox.NewMessageID(acc.Address), Date: s.Now().In(s.location(ctx))}
	o.From.Name, o.From.Address = acc.FromName, acc.Address
	if o.To, o.Cc, err = cleanAddresses(a.To, a.Cc); err != nil {
		return fail(err)
	}
	if answers != nil {
		if len(o.To) == 0 {
			o.To, _ = answerTo(*answers, acc, false)
		}
		if o.Subject == "" {
			o.Subject = reSubject(answers.Subject)
		}
		o.InReplyTo, o.Refs = answering(*answers)
	}
	o.Subject = oneLine(o.Subject)
	return acc, o, old, nil
}

// moreOfDraft gives a draft its hidden recipients and returns copies of its
// files. What the bot leaves out stays as it is in the old draft.
func (s *Service) moreOfDraft(ctx context.Context, call tools.Call, a draftArgs, account string, o *mailbox.Outgoing, old *storedMail) (files []approvals.EmailFile, err error) {
	if o.Bcc, err = cleanBcc(a.Bcc, o.To, o.Cc); err != nil {
		return nil, err
	}
	if old != nil && (a.Bcc == nil || a.Files == nil) {
		bcc, l, err := s.draftExtras(ctx, account, *old)
		if err != nil {
			return nil, err
		}
		files = l
		if a.Bcc == nil {
			o.Bcc = hiddenOnly(bcc, o.To, o.Cc)
		}
	}
	if a.Files != nil {
		s.dropCopies(files)
		return s.attach(ctx, call, a.Files)
	}
	return files, nil
}

// draftAccount finds the mails that a draft names and the account they are
// in, which must be the same for all.
func (s *Service) draftAccount(ctx context.Context, call tools.Call, a draftArgs) (acc domain.MailAccount, answers, old *storedMail, err error) {
	for _, x := range []struct {
		id  string
		dst **storedMail
	}{{a.Answers, &answers}, {a.Replaces, &old}} {
		if x.id == "" {
			continue
		}
		m, in, err := s.mail(ctx, call, x.id)
		if err != nil {
			return acc, nil, nil, err
		}
		if acc.ID != "" && acc.ID != in.ID {
			return acc, nil, nil, errorf("These mails are in different accounts.")
		}
		acc, *x.dst = in, &m
	}
	if acc.ID != "" && a.Account == "" {
		return acc, answers, old, nil
	}
	named, err := s.account(ctx, call, a.Account)
	if err == nil && acc.ID != "" && acc.ID != named.ID {
		err = errorf("The mail belongs to %s.", acc.Address)
	}
	return named, answers, old, err
}

// storeDraft puts a mail into the drafts folder and into the copy. id is ""
// when the draft is on the server, but did not get into the copy.
func (s *Service) storeDraft(ctx context.Context, account string, raw []byte, messageID string) (id string, err error) {
	stored := false
	err = s.with(ctx, account, func(c *mailbox.Conn) error {
		f, err := s.ensureRole(ctx, c, account, mailbox.RoleDrafts, "Drafts")
		if err != nil {
			return err
		}
		if _, err := c.Append(f.Name, []string{imap.DraftFlag, imap.SeenFlag}, s.Now(), raw); err != nil {
			return err
		}
		stored = true
		uid, err := findIn(c, f.Name, messageID)
		if err != nil || uid == 0 {
			return err
		}
		if err := s.openToAdd(ctx, c, account, f); err != nil {
			return err
		}
		ms, _, err := c.Messages([]uint32{uid})
		if err != nil {
			return err
		}
		got, err := s.copy.add(ctx, account, f.Name, ms, time.Time{})
		if len(got) > 0 {
			id = got[0]
		}
		return err
	})
	if stored {
		return id, nil
	}
	return "", err
}
