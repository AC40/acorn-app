package mailaccounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/tools"
)

// sameMail is how long the same mail counts as "already sent".
const sameMail = 24 * time.Hour

// Limits of a mail that goes out.
const (
	maxRecipients = 50
	maxOutText    = 100_000 // characters
)

// letter is a mail that a bot wants to send.
type letter struct {
	account domain.MailAccount
	title   string
	mail    approvals.Email
	reason  string
	again   bool
	notes   []domain.ApprovalWarning
	// answers is the mail this one answers, draft the draft it is made of.
	answers *storedMail
	draft   *storedMail
}

// hash is the same for two mails that are the same mail.
func (l letter) hash(m approvals.Email) string {
	to, cc := slices.Clone(m.To), slices.Clone(m.Cc)
	slices.Sort(to)
	slices.Sort(cc)
	thread := ""
	if l.answers != nil {
		thread = l.answers.MessageID
	}
	parts := []string{l.account.ID, strings.Join(to, ","), strings.Join(cc, ","), m.Subject, strings.TrimSpace(m.Text), thread}
	if len(m.Bcc)+len(m.Files) > 0 {
		bcc := slices.Clone(m.Bcc)
		slices.Sort(bcc)
		parts = append(parts, strings.Join(bcc, ","))
		for _, f := range m.Files {
			parts = append(parts, f.Name, f.SHA256)
		}
	}
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// complete shows a mail the way it goes out.
func complete(m approvals.Email) string {
	lines := []string{"From: " + m.From, "To: " + strings.Join(m.To, ", ")}
	if len(m.Cc) > 0 {
		lines = append(lines, "Cc: "+strings.Join(m.Cc, ", "))
	}
	if len(m.Bcc) > 0 {
		lines = append(lines, "Bcc (hidden from the others): "+strings.Join(m.Bcc, ", "))
	}
	if len(m.Files) > 0 {
		lines = append(lines, "Files: "+approvals.FilesText(m.Files))
	}
	return strings.Join(append(lines, "Subject: "+m.Subject, "", m.Text), "\n")
}

func checkMail(m approvals.Email) error {
	n := len(m.Everybody())
	switch {
	case len(m.To) == 0:
		return errorf("to is empty: a mail needs a recipient.")
	case n > maxRecipients:
		return errorf("A mail can go to %d people at most.", maxRecipients)
	case strings.TrimSpace(m.Text) == "":
		return errorf("text is empty.")
	case m.Subject == "":
		return errorf("A mail needs a subject.")
	case len([]rune(m.Text)) > maxOutText:
		return errorf("The text is too long: %d characters at most.", maxOutText)
	}
	for _, a := range m.Everybody() {
		if _, err := mailbox.EnvelopeAddress(a); err != nil {
			return errorf("%s", plainError(err))
		}
	}
	return nil
}

// before finds what already went out with the same words.
func (s *Service) before(ctx context.Context, account string, since time.Time, hashes ...string) (domain.OutgoingMail, bool, error) {
	for _, h := range hashes {
		l, err := s.Store.SameOutgoingMail(ctx, account, h, since)
		if err != nil {
			return domain.OutgoingMail{}, false, err
		}
		if len(l) > 0 {
			return l[0], true, nil
		}
	}
	return domain.OutgoingMail{}, false, nil
}

func (s *Service) beforeText(ctx context.Context, m domain.OutgoingMail) string {
	at := m.CreatedAt.In(s.location(ctx)).Format("2006-01-02 15:04")
	switch m.State {
	case domain.MailSent:
		return "The same mail already went out at " + at + "."
	case domain.MailSendUnknown:
		return "The same mail was tried at " + at + ", and it is not certain whether it went out."
	}
	return "The same mail is being sent right now."
}

// send asks the user and sends exactly what they allowed. It never sends the
// same mail twice without a new yes, and never says "sent" without the word
// of the server.
func (s *Service) send(ctx context.Context, call tools.Call, l letter) (tools.Result, error) {
	defer func() { s.dropCopies(l.mail.Files) }()
	begin := s.Now()
	if err := s.maySend(ctx, &l, begin); err != nil {
		return tools.Result{}, err
	}
	m, changed, err := s.askToSend(ctx, call, l)
	if err != nil {
		return tools.Result{}, err
	}
	ctx = context.WithoutCancel(ctx)
	acc, err := s.asBefore(ctx, call, l)
	if err != nil {
		return tools.Result{}, err
	}
	text, err := s.sendAllowed(ctx, call.BotID, acc, l, m, begin)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(text + changed), nil
}

// sendAllowed sends a mail that the user has allowed, and says how it went.
func (s *Service) sendAllowed(ctx context.Context, botID string, acc domain.MailAccount, l letter, m approvals.Email, begin time.Time) (string, error) {
	files, err := s.attachments(ctx, m.Files)
	if err != nil {
		return "", errorf("%s Nothing was sent.", err)
	}
	out, err := s.reserve(ctx, botID, acc, l, m, begin)
	if err != nil {
		return "", err
	}
	raw, err := s.handOver(ctx, acc, l, m, files, out)
	if err != nil {
		return "", err
	}
	s.Log.Info("mail: sent", "account", acc.ID)
	return fmt.Sprintf("Sent from %s to %s%s.%s", acc.Address, got(m), withFiles(m.Files), s.afterwards(ctx, acc, out, raw, l)), nil
}

// maySend checks a mail before the user is asked, and completes it. When the
// same mail went out before, the card says so.
func (s *Service) maySend(ctx context.Context, l *letter, begin time.Time) error {
	if err := cannotSend(l.account); err != nil {
		return errorf("%s You can keep the text as a draft with mailbox_draft.", err)
	}
	old, was, err := s.ready(ctx, l, begin)
	if err != nil || !was {
		return err
	}
	if !l.again || old.State == domain.MailSendingNow {
		return errorf("%s Nothing was sent now. Tell the user. Only when they want it a second time, call this again with again: true.", s.beforeText(ctx, old))
	}
	l.notes = append(l.notes, s.secondTime(ctx, old))
	return nil
}

// cannotSend says why nothing goes out from an account, or nil.
func cannotSend(a domain.MailAccount) error {
	switch a.Sending {
	case domain.MailSendingOn:
		return nil
	case domain.MailSendingBlocked:
		return errorf("Nothing was sent. %s", switchedOff(a.Address))
	}
	return errorf("%s is set up for reading only, so nothing was sent. The user can set up sending in Settings › Connections.", a.Address)
}

// ready completes a mail, checks it, and finds the same mail when that went out
// within the last day.
func (s *Service) ready(ctx context.Context, l *letter, begin time.Time) (old domain.OutgoingMail, was bool, err error) {
	l.mail.From, l.mail.Subject = l.account.Address, oneLine(l.mail.Subject)
	if err := checkMail(l.mail); err != nil {
		return old, false, err
	}
	return s.before(ctx, l.account.ID, begin.Add(-sameMail), l.hash(l.mail))
}

// secondTime tells the user on the card that the mail went out before.
func (s *Service) secondTime(ctx context.Context, old domain.OutgoingMail) domain.ApprovalWarning {
	return domain.ApprovalWarning{Kind: domain.WarnIrreversible, Text: s.beforeText(ctx, old)}
}

// askToSend shows the mail to the user and returns it as they left it.
// changed tells the bot what they changed.
func (s *Service) askToSend(ctx context.Context, call tools.Call, l letter) (m approvals.Email, changed string, err error) {
	r := s.request(ctx, call)
	r.Title, r.Preview, r.Input, r.Reason = l.title, complete(l.mail), domain.MustJSON(l.mail), l.reason
	r.Editable, r.Notes = "email", l.notes
	d := s.Approvals.Check(ctx, r)
	if !d.Allowed {
		return m, "", modelError{d.Refused("nothing was sent")}
	}
	if len(d.Input) == 0 {
		return l.mail, "", nil
	}
	if err := json.Unmarshal(d.Input, &m); err != nil {
		return m, "", errorf("The changed mail could not be read, so nothing was sent.")
	}
	if err := checkMail(m); err != nil {
		return m, "", errorf("Nothing was sent. %s", err)
	}
	return m, "\n\nThe user changed the mail before it went out. " + approvals.EditsText(d.Edits), nil
}

// asBefore makes sure that what the user was asked about is still as it was,
// and returns the account.
func (s *Service) asBefore(ctx context.Context, call tools.Call, l letter) (domain.MailAccount, error) {
	open, err := s.stillOpen(ctx, call, "sent", l.account)
	if err != nil {
		return domain.MailAccount{}, err
	}
	acc := open[0]
	if acc.Sending != domain.MailSendingOn {
		return acc, errorf("The settings of %s changed while the user was asked, so nothing was sent. Try again.", acc.Address)
	}
	if l.draft != nil {
		return acc, s.sameDraft(ctx, acc.ID, *l.draft)
	}
	return acc, nil
}

// reserve notes the mail in the outbox before it goes out, unless the same
// mail got there first.
func (s *Service) reserve(ctx context.Context, botID string, acc domain.MailAccount, l letter, m approvals.Email, begin time.Time) (domain.OutgoingMail, error) {
	now := s.Now()
	out := domain.OutgoingMail{ID: domain.NewID(), AccountID: acc.ID, BotID: botID, MessageID: mailbox.NewMessageID(acc.Address), AskHash: l.hash(l.mail), SentHash: l.hash(m),
		Recipients: m.Everybody(), Subject: m.Subject, State: domain.MailSendingNow, CreatedAt: now, UpdatedAt: now}
	since := begin
	if !l.again {
		since = begin.Add(-sameMail)
	}
	s.outMu.Lock()
	defer s.outMu.Unlock()
	old, was, err := s.before(ctx, acc.ID, since, out.AskHash, out.SentHash)
	if was {
		return out, errorf("%s Nothing was sent now.", s.beforeText(ctx, old))
	}
	if err == nil {
		err = s.Store.SaveOutgoingMail(ctx, out)
	}
	if err != nil {
		s.Log.Error("mail: the outbox could not be written", "account", acc.ID, "err", err)
		return out, errorf("The outbox could not be written, so nothing was sent.")
	}
	return out, nil
}

// handOver gives the mail to the server and notes in the outbox how that
// ended. It returns the copy for the sent folder.
func (s *Service) handOver(ctx context.Context, acc domain.MailAccount, l letter, m approvals.Email, files []mailbox.Attachment, out domain.OutgoingMail) ([]byte, error) {
	o := mailbox.Outgoing{From: mail.Address{Name: acc.FromName, Address: acc.Address}, To: m.To, Cc: m.Cc, ReplyTo: m.ReplyTo, Subject: m.Subject, Text: m.Text,
		MessageID: out.MessageID, Date: s.Now().In(s.location(ctx)), Files: files}
	if l.answers != nil {
		o.InReplyTo, o.Refs = answering(*l.answers)
	}
	raw, err := mailbox.Compose(o)
	if err == nil {
		err = s.deliver(ctx, acc, out.Recipients, raw)
	}
	who := got(m)
	switch {
	case err == nil:
	case errors.Is(err, mailbox.ErrMaybeSent):
		// The line broke after the whole mail was there. Only the folder with
		// the sent mail can tell.
		if !s.inSent(ctx, acc.ID, out.MessageID, s.timing.sent, nil) {
			s.ended(ctx, out, domain.MailSendUnknown, "The connection broke at the end.")
			return nil, errorf("It is not certain whether the mail to %s went out: the connection broke before the server confirmed it. Do not send it again by yourself. Tell the user to look into the sent folder, or to ask the recipient.", who)
		}
	default:
		s.ended(ctx, out, domain.MailSendFailed, plainError(err))
		s.Log.Info("mail: not sent", "account", acc.ID, "err", kindOf(err))
		return nil, errorf("The mail to %s was not sent: %s", who, notSent(acc, err))
	}
	s.ended(ctx, out, domain.MailSent, "")
	if len(m.Bcc) > 0 {
		// The copy of the user names everybody, as in a mail program.
		o.Bcc = m.Bcc
		if own, err := mailbox.Compose(o); err == nil {
			raw = own
		}
	}
	return raw, nil
}

func answering(m storedMail) (inReplyTo string, refs []string) {
	refs = slices.Clone(m.Refs)
	if len(refs) == 0 && m.InReplyTo != "" {
		refs = []string{m.InReplyTo}
	}
	if m.MessageID != "" {
		refs = append(refs, m.MessageID)
	}
	if len(refs) > 20 { // the first and the last ones carry the thread
		refs = append(refs[:1:1], refs[len(refs)-19:]...)
	}
	return m.MessageID, refs
}

func (s *Service) ended(ctx context.Context, m domain.OutgoingMail, state, detail string) {
	m.State, m.Detail, m.UpdatedAt = state, detail, s.Now()
	if err := s.Store.SaveOutgoingMail(ctx, m); err != nil {
		s.Log.Error("mail: the outbox could not be written", "account", m.AccountID, "state", state)
	}
}

// deliver hands the mail to the server for sending.
func (s *Service) deliver(ctx context.Context, a domain.MailAccount, to []string, raw []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	try := func() error {
		_, out, err := s.credentials(ctx, a)
		if err != nil {
			return err
		}
		for _, x := range senders(out) {
			if err = mailbox.Send(ctx, x, a.Address, to, raw); !errors.Is(err, mailbox.ErrSignIn) {
				return err
			}
		}
		return err
	}
	err := try()
	if errors.Is(err, mailbox.ErrSignIn) && !errors.Is(err, mailbox.ErrSwitchedOff) && a.Auth == domain.MailAuthMicrosoft {
		s.ms.dropAccess(ctx, a.ID) // the token may have ended early
		err = try()
	}
	if errors.Is(err, mailbox.ErrSwitchedOff) {
		s.setSending(ctx, a.ID, domain.MailSendingOn, domain.MailSendingBlocked)
	}
	return err
}

func notSent(a domain.MailAccount, err error) string {
	var no *mailbox.RefusedError
	switch {
	case errors.As(err, &no) && no.Recipient != "":
		return fmt.Sprintf("the server refuses the recipient %s (%q). Nobody got it.", no.Recipient, no.Info)
	case errors.As(err, &no):
		return fmt.Sprintf("the server refuses it (%q).", no.Info)
	case errors.Is(err, mailbox.ErrSwitchedOff):
		return switchedOff(a.Address) + " You can keep the text as a draft with mailbox_draft."
	case errors.Is(err, mailbox.ErrSignIn):
		return "the server for sending does not accept the sign-in. The user can check " + a.Address + " in Settings › Connections."
	}
	return plainError(err)
}

// inSent looks for a mail in the folder with the sent mail. When it is there,
// read may look at it.
func (s *Service) inSent(ctx context.Context, account, messageID string, waits []time.Duration, read func(c *mailbox.Conn, uid uint32) error) bool {
	for i := 0; ; i++ {
		found := false
		look, cancel := context.WithTimeout(ctx, time.Minute)
		err := s.with(look, account, func(c *mailbox.Conn) error {
			f, ok, err := roleFolder(c, mailbox.RoleSent)
			if err != nil || !ok {
				return err
			}
			uid, err := findIn(c, f, messageID)
			if found = uid != 0; found && read != nil {
				err = read(c, uid)
			}
			return err
		})
		cancel()
		if found {
			return true
		}
		if i >= len(waits) || errors.Is(err, errGone) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(waits[i]):
		}
	}
}

func roleFolder(c *mailbox.Conn, role string) (string, bool, error) {
	l, err := c.Folders()
	if err != nil {
		return "", false, err
	}
	for _, f := range l {
		if f.Role == role {
			return f.Name, true, nil
		}
	}
	return "", false, nil
}

// findIn opens a folder and looks for a Message-ID, 0 = not there.
func findIn(c *mailbox.Conn, folder, messageID string) (uint32, error) {
	if messageID == "" {
		return 0, nil
	}
	if _, err := c.Open(folder, false); err != nil {
		return 0, err
	}
	crit := imap.NewSearchCriteria()
	crit.Header.Set("Message-Id", messageID)
	uids, err := c.Search(crit)
	if err != nil || len(uids) == 0 {
		return 0, err
	}
	return uids[len(uids)-1], nil
}

// keepsSent: these services put a sent mail into the sent folder themselves.
func keepsSent(a domain.MailAccount) bool {
	if a.Auth == domain.MailAuthMicrosoft {
		return true
	}
	h := strings.ToLower(a.SMTP.Host)
	return strings.HasSuffix(h, ".gmail.com") || strings.HasSuffix(h, ".googlemail.com") || strings.HasSuffix(h, ".office365.com")
}

// afterwards does what a mail program does after sending: the copy in the
// sent folder, the mark at the answered mail, and the draft that is done.
// The mail is out; what goes wrong here is only told.
func (s *Service) afterwards(ctx context.Context, a domain.MailAccount, out domain.OutgoingMail, raw []byte, l letter) string {
	ctx, cancel := context.WithTimeout(ctx, time.Minute+moreTime(raw))
	defer cancel()
	var notes []string
	if !keepsSent(a) {
		err := s.with(ctx, a.ID, func(c *mailbox.Conn) error {
			f, err := s.ensureRole(ctx, c, a.ID, mailbox.RoleSent, "Sent")
			if err != nil {
				return err
			}
			if uid, err := findIn(c, f.Name, out.MessageID); err != nil || uid != 0 {
				return err
			}
			_, err = c.Append(f.Name, []string{imap.SeenFlag}, s.Now(), raw)
			return err
		})
		if err != nil {
			notes = append(notes, "The copy for the sent folder could not be saved.")
		}
	}
	if l.answers != nil {
		_ = s.flag(ctx, a.ID, []storedMail{*l.answers}, map[string]bool{imap.AnsweredFlag: true})
	}
	if l.draft != nil {
		if _, err := s.moveMails(ctx, a.ID, []storedMail{*l.draft}, mailbox.RoleTrash); err != nil {
			notes = append(notes, "The draft is still in the drafts folder.")
		}
	}
	if w := s.worker(a.ID); w != nil {
		w.look()
	}
	if len(notes) == 0 {
		return ""
	}
	return " " + strings.Join(notes, " ")
}

// sameDraft makes sure that a draft is still there as it was. A mail program
// that changes a draft stores a new one and removes the old one.
func (s *Service) sameDraft(ctx context.Context, account string, m storedMail) error {
	look, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	there := false
	err := s.with(look, account, func(c *mailbox.Conn) error {
		for _, p := range m.Places {
			if p.Role != mailbox.RoleDrafts {
				continue
			}
			uids, err := s.present(look, c, account, p.Folder, []uint32{p.UID}, false)
			if err != nil {
				return err
			}
			there = there || len(uids) > 0
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrMoved) {
		return errorf("It could not be checked whether the draft is still the same, so nothing was sent: %s", plainError(err))
	}
	if !there {
		return errorf("The draft was changed or removed while the user was asked, so nothing was sent. Read the draft again, and ask again if the user still wants it.")
	}
	return nil
}

// settleOutbox looks at mails whose sending was cut off by the end of the
// server. They are not sent again. When the sent folder does not have them,
// the user is told.
func (s *Service) settleOutbox(ctx context.Context) error {
	open, err := s.Store.OutgoingMailIn(ctx, domain.MailSendingNow)
	if err != nil {
		return err
	}
	if len(open) == 0 {
		return nil
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for _, m := range open {
			found := s.inSent(ctx, m.AccountID, m.MessageID, s.timing.sent, nil)
			if ctx.Err() != nil {
				return // the mail stays open for the next start
			}
			if found {
				s.ended(ctx, m, domain.MailSent, "")
				continue
			}
			if _, err := s.Notify.Notify(ctx, m.BotID, "Check a mail", fmt.Sprintf("Acorn stopped while it was sending “%s” to %s. It may not have gone out. Look into your sent folder.",
				domain.Truncate(m.Subject, 80), domain.Truncate(strings.Join(m.Recipients, ", "), 120)), nil); err != nil {
				s.Log.Error("mail: tell the user about a mail that was cut off", "err", err)
				continue
			}
			s.ended(ctx, m, domain.MailSendUnknown, "Acorn stopped while it was sending.")
		}
	}()
	return nil
}
