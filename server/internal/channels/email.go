package channels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/httpx"
	"acorn/internal/mailbox"
)

type Provider string

const ProviderAccount Provider = "account"

type emailConfig struct {
	Provider       Provider `json:"provider"`
	AccountAddress string   `json:"accountAddress"`
	BotAddresses   []string `json:"botAddresses"`
	MatchAll       bool     `json:"matchAll"`
	WatchFolder    string   `json:"watchFolder"`
	Folder         string   `json:"folder"`
	Move           bool     `json:"move"`
	PollSeconds    int      `json:"pollSeconds"`
	AllowedSenders []string `json:"allowedSenders,omitempty"`

	FromAddress string   `json:"fromAddress,omitempty"`
	OwnAddrs    []string `json:"ownAddrs,omitempty"`

	Primed      bool     `json:"primed,omitempty"`
	Seen        []string `json:"seen,omitempty"`
	Delivered   int      `json:"delivered,omitempty"`
	Skipped     int      `json:"skipped,omitempty"`
	LastSkipped string   `json:"lastSkipped,omitempty"`
	SkipReason  string   `json:"skipReason,omitempty"`

	accountMailbox
}

type EmailInfo struct {
	Provider        Provider `json:"provider"`
	MailAccountID   string   `json:"mailAccountId,omitempty"`
	AccountAddress  string   `json:"accountAddress"`
	BotAddresses    []string `json:"botAddresses"`
	MatchAll        bool     `json:"matchAll"`
	WatchFolder     string   `json:"watchFolder"`
	Folder          string   `json:"folder"`
	Move            bool     `json:"move"`
	PollSeconds     int      `json:"pollSeconds"`
	AllowedSenders  []string `json:"allowedSenders"`
	FromAddress     *string  `json:"fromAddress"`
	FromNote        *string  `json:"fromNote"`
	Delivered       int      `json:"delivered"`
	Skipped         int      `json:"skipped"`
	LastSkippedFrom *string  `json:"lastSkippedFrom"`
}

type EmailInput struct {
	Provider       *Provider `json:"provider,omitempty"`
	MailAccountID  *string   `json:"mailAccountId,omitempty"`
	AccountAddress *string   `json:"accountAddress,omitempty"`
	BotAddresses   *[]string `json:"botAddresses,omitempty"`
	MatchAll       *bool     `json:"matchAll,omitempty"`
	WatchFolder    *string   `json:"watchFolder,omitempty"`
	Folder         *string   `json:"folder,omitempty"`
	Move           *bool     `json:"move,omitempty"`
	PollSeconds    *int      `json:"pollSeconds,omitempty"`
	AllowedSenders *[]string `json:"allowedSenders,omitempty"`
}

func (e *emailConfig) clone() *emailConfig {
	if e == nil {
		return nil
	}
	c := *e
	c.BotAddresses, c.AllowedSenders, c.OwnAddrs = slices.Clone(e.BotAddresses), slices.Clone(e.AllowedSenders), slices.Clone(e.OwnAddrs)
	c.Seen, c.UnmovedMails = slices.Clone(e.Seen), slices.Clone(e.UnmovedMails)
	return &c
}

func (e *emailConfig) title() string {
	if len(e.BotAddresses) > 0 {
		return e.BotAddresses[0]
	}
	return e.AccountAddress
}

func (e *emailConfig) show(c *Channel) {
	c.Email = &EmailInfo{Provider: e.Provider, MailAccountID: e.MailAccountID, AccountAddress: e.AccountAddress,
		BotAddresses: domain.NonNil(e.BotAddresses), MatchAll: e.MatchAll, WatchFolder: e.WatchFolder, Folder: e.Folder,
		Move: e.Move, PollSeconds: e.PollSeconds, AllowedSenders: domain.NonNil(e.AllowedSenders),
		Delivered: e.Delivered, Skipped: e.Skipped, LastSkippedFrom: domain.StrPtr(e.LastSkipped),
		FromAddress: domain.StrPtr(e.FromAddress), FromNote: domain.StrPtr(e.fromNote())}
}

func (e *emailConfig) fromNote() string {
	if a := e.answersTo(); a != "" {
		return "Mail from the bot is sent from " + e.FromAddress + ". Answers to it come back to " + a + "."
	}
	return ""
}

func setText(dst, v *string) {
	if v != nil {
		*dst = strings.TrimSpace(*v)
	}
}

func (e *emailConfig) merge(in *EmailInput) {
	old := *e
	set(&e.Provider, in.Provider)
	if e.Provider == "" {
		e.Provider = ProviderAccount
	}
	set(&e.Move, in.Move)
	set(&e.MatchAll, in.MatchAll)
	setText(&e.WatchFolder, in.WatchFolder)
	setText(&e.Folder, in.Folder)
	if in.BotAddresses != nil {
		e.BotAddresses = cleanList(*in.BotAddresses)
	}
	if in.AllowedSenders != nil {
		e.AllowedSenders = cleanList(*in.AllowedSenders)
	}
	set(&e.PollSeconds, in.PollSeconds)
	if e.WatchFolder == "" {
		e.WatchFolder = "Inbox"
	}
	if e.Folder == "" {
		e.Folder = "Acorn"
	}
	if e.PollSeconds <= 0 {
		e.PollSeconds = 60
	}
	e.PollSeconds = max(e.PollSeconds, 15)
	setText(&e.MailAccountID, in.MailAccountID)
	if e.otherMailbox(old) {
		e.startAnew()
	}
	if e.otherMailbox(old) || !e.Move {
		e.UnmovedMails = nil
	}
}

func (e *emailConfig) startAnew() {
	e.Primed, e.Seen, e.Cursor = false, nil, mailbox.Cursor{}
}

func (e *emailConfig) otherMailbox(old emailConfig) bool {
	return old.MailAccountID != e.MailAccountID || !strings.EqualFold(old.WatchFolder, e.WatchFolder)
}

func cleanList(in []string) []string {
	var out []string
	for _, v := range in {
		for _, p := range strings.Split(v, ",") {
			p = strings.ToLower(strings.TrimSpace(p))
			if p != "" && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func (e *emailConfig) check(ctx context.Context, s *Service, _ string, all Input) (setup, error) {
	in, old := all.Email, *e
	if in == nil {
		return setup{}, nil
	}
	e.merge(in)
	switch {
	case e.Provider != ProviderAccount:
		return setup{}, httpx.Invalid("Email channels use a mail account.", "Add the mailbox in Settings › Connections, then choose it here.")
	case len(e.BotAddresses) == 0 && !e.MatchAll:
		return setup{}, httpx.Invalid("Enter the bot's address (the address mail for the bot is sent to).", "Or let every mail in the folder go to the bot.")
	case e.Move && strings.EqualFold(strings.Trim(e.Folder, "/"), strings.Trim(e.WatchFolder, "/")):
		return setup{}, httpx.Invalid("The bot's folder must differ from the watched folder.", "")
	}
	return s.checkMailAccount(ctx, e, in, old)
}

func (s *Service) pollLock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mail[id]
	if m == nil {
		m = &sync.Mutex{}
		s.mail[id] = m
	}
	return m
}

func (e *emailConfig) run(ctx context.Context, s *Service, id string, kick <-chan struct{}) {
	fails := 0
	for ctx.Err() == nil {
		r, ok := s.get(id)
		if !ok {
			return
		}
		wait := time.Duration(r.Email.PollSeconds) * time.Second
		err := s.checkEmail(ctx, id)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			fails++
			wait = max(wait, backoff(fails))
		default:
			fails = 0
		}
		if !sleepOrKick(ctx, wait, kick) {
			return
		}
	}
}

func signInProblem(err error) string {
	if errors.Is(err, mailbox.ErrSignIn) {
		return "The mail server does not accept the password any more. Enter it again in Settings › Connections."
	}
	return ""
}

func (s *Service) checkEmail(ctx context.Context, id string) error {
	err := s.pollEmail(ctx, id)
	switch again := signInProblem(err); {
	case ctx.Err() != nil:
	case again != "":
		s.setStatus(id, StateNeedsSignIn, again)
	case err != nil:
		s.setStatus(id, StateError, err.Error())
	default:
		msg := ""
		if r, ok := s.get(id); ok {
			msg = r.Email.skipped()
		}
		s.setStatus(id, StateConnected, msg)
	}
	return err
}

func (s *Service) pollEmail(ctx context.Context, id string) error {
	lock := s.pollLock(id)
	lock.Lock()
	defer lock.Unlock()
	r, ok := s.get(id)
	switch {
	case !ok:
		return errNotFound
	case r.Email.Provider != ProviderAccount:
		return errors.New("Acorn reads mail only through a mail account now. Edit this channel and choose one.")
	}
	return s.pollAccount(ctx, r)
}

func (e *emailConfig) test(ctx context.Context, s *Service, r record) (ok bool, message string) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.checkEmail(ctx, r.ID); err != nil {
		return false, cmp.Or(signInProblem(err), err.Error())
	}
	return true, "The mailbox was checked."
}

const (
	skipSender  = "the sender is not on the list"
	skipForged  = "the mail server says that it does not come from this address"
	skipAuto    = "it is an automatic answer"
	skipSenders = "it names no sender, or several"
)

func (e *emailConfig) skipped() string {
	if e.LastSkipped == "" {
		return ""
	}
	return fmt.Sprintf("Mail from %s was not delivered: %s.", e.LastSkipped, cmp.Or(e.SkipReason, skipSender))
}

func (s *Service) markHandledBeforeMove(ctx context.Context, id, key, from, skip string, mail mailNumber) error {
	_, err := s.update(context.WithoutCancel(ctx), id, true, func(r *record) bool {
		e := r.Email
		e.see(key)
		if e.Move {
			e.UnmovedMails = append(e.UnmovedMails, mail)
		}
		if skip == "" {
			e.Delivered++
		} else {
			e.Skipped++
			e.LastSkipped, e.SkipReason = domain.Truncate(from, 100), skip
		}
		return true
	})
	if err == nil && skip == "" {
		s.touched(ctx, id)
	}
	return err
}

func (e *emailConfig) see(key string) { e.Seen = keepLast(append(e.Seen, key), 500) }

func keepLast(ids []string, n int) []string { return ids[max(0, len(ids)-n):] }

const (
	maxMailAttachment  = 25 << 20
	maxMailAttachments = 50 << 20
	maxMailText        = 100_000
)

type mailContent struct {
	text  string
	cut   bool
	files []domain.AttachmentRef
	notes []string
}

type mailFile struct {
	name, mimeType string
	load           func(limit int64) ([]byte, error)
}

func (s *Service) takeFiles(ctx context.Context, m *mailContent, files []mailFile) error {
	left := int64(maxMailAttachments)
	for _, f := range files {
		name, limit := domain.Truncate(f.name, 120), min(maxMailAttachment, left)
		data, err := f.load(limit)
		switch {
		case errors.Is(err, mailbox.ErrTooBig):
			m.notes = append(m.notes, name+" was too large to bring in")
			continue
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, mailbox.ErrUnreachable), errors.Is(err, mailbox.ErrBusy), errors.Is(err, mailbox.ErrSignIn):
			return err
		case err != nil:
			m.notes = append(m.notes, name+" could not be downloaded")
			continue
		}
		left -= int64(len(data))
		ref, err := s.saveUpload(ctx, f.name, f.mimeType, data)
		if err != nil {
			m.notes = append(m.notes, name+" could not be stored")
			continue
		}
		m.files = append(m.files, ref)
	}
	return ctx.Err()
}

func (s *Service) deliverMail(ctx context.Context, botID string, m mailContent, src *domain.MessageSource) error {
	text := domain.Truncate(m.text, maxMailText)
	if m.cut || text != m.text {
		text += "\n\n[The rest of the email was cut off.]"
	}
	if len(m.notes) > 0 {
		text += "\n\n[Acorn: " + strings.Join(m.notes, "; ") + ".]"
	}
	if strings.TrimSpace(text) == "" && len(m.files) == 0 {
		text = "(The email has no text.)"
	}
	_, err := s.Engine.SendUserMessage(context.WithoutCancel(ctx), botID, engine.MessageInput{Text: text, Attachments: m.files, Source: src})
	return err
}
