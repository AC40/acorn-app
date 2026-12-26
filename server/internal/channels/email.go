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

// Provider is what stands behind an email channel.
type Provider string

const (
	// ProviderAccount is a mail account of the user from Settings › Connections,
	// over IMAP and SMTP (mailaccount.go).
	ProviderAccount Provider = "account"
	// ProviderZoho is Zoho Mail over its API (zoho.go).
	ProviderZoho Provider = "zoho"
)

// emailConfig is the stored setup and state of an email channel.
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

	// Found at setup.
	FromAddress string   `json:"fromAddress,omitempty"`
	OwnAddrs    []string `json:"ownAddrs,omitempty"`

	// What was read. Primed: the first look is over.
	Primed      bool     `json:"primed,omitempty"`
	Seen        []string `json:"seen,omitempty"`
	Delivered   int      `json:"delivered,omitempty"`
	Skipped     int      `json:"skipped,omitempty"`
	LastSkipped string   `json:"lastSkipped,omitempty"`
	SkipReason  string   `json:"skipReason,omitempty"`

	// Only the one of the provider is in use.
	zohoMailbox
	accountMailbox
}

// EmailInfo is the email part of a channel's public view.
type EmailInfo struct {
	Provider           Provider `json:"provider"`
	MailAccountID      string   `json:"mailAccountId,omitempty"`
	DataCenter         string   `json:"dataCenter"`
	AccountAddress     string   `json:"accountAddress"`
	BotAddresses       []string `json:"botAddresses"`
	MatchAll           bool     `json:"matchAll"`
	WatchFolder        string   `json:"watchFolder"`
	Folder             string   `json:"folder"`
	Move               bool     `json:"move"`
	PollSeconds        int      `json:"pollSeconds"`
	AllowedSenders     []string `json:"allowedSenders"`
	ClientID           string   `json:"clientId"`
	ClientSecretSecret string   `json:"clientSecretSecret"`
	RefreshTokenSecret string   `json:"refreshTokenSecret"`
	FromAddress        *string  `json:"fromAddress"`
	FromNote           *string  `json:"fromNote"`
	MovedAtStart       *int     `json:"movedAtStart"`
	Delivered          int      `json:"delivered"`
	Skipped            int      `json:"skipped"`
	LastSkippedFrom    *string  `json:"lastSkippedFrom"`
}

// EmailInput sets up an email channel: "zoho" (Zoho Mail API), or "account"
// with a mail account of the user.
type EmailInput struct {
	Provider       *Provider `json:"provider,omitempty"`
	MailAccountID  *string   `json:"mailAccountId,omitempty"`
	DataCenter     *string   `json:"dataCenter,omitempty"`
	AccountAddress *string   `json:"accountAddress,omitempty"`
	BotAddresses   *[]string `json:"botAddresses,omitempty"`
	MatchAll       *bool     `json:"matchAll,omitempty"`
	WatchFolder    *string   `json:"watchFolder,omitempty"`
	Folder         *string   `json:"folder,omitempty"`
	Move           *bool     `json:"move,omitempty"`
	PollSeconds    *int      `json:"pollSeconds,omitempty"`
	AllowedSenders *[]string `json:"allowedSenders,omitempty"`
	ClientID       *string   `json:"clientId,omitempty"`
	// The client secret: pasted, or the name of a vault secret.
	ClientSecret       *string `json:"clientSecret,omitempty"`
	ClientSecretSecret *string `json:"clientSecretSecret,omitempty"`
	// The sign-in: a one-time Self Client code that Acorn trades for a
	// refresh token, a pasted refresh token, or a vault secret holding one.
	GrantCode          *string `json:"grantCode,omitempty"`
	RefreshToken       *string `json:"refreshToken,omitempty"`
	RefreshTokenSecret *string `json:"refreshTokenSecret,omitempty"`
	// Advanced: other hosts than the data center's (tests, proxies).
	AccountsURL *string `json:"accountsUrl,omitempty"`
	APIURL      *string `json:"apiUrl,omitempty"`
}

func (e *emailConfig) clone() *emailConfig {
	if e == nil {
		return nil
	}
	c := *e
	c.BotAddresses, c.AllowedSenders, c.OwnAddrs = slices.Clone(e.BotAddresses), slices.Clone(e.AllowedSenders), slices.Clone(e.OwnAddrs)
	c.Seen, c.Unmoved, c.UnmovedMails = slices.Clone(e.Seen), slices.Clone(e.Unmoved), slices.Clone(e.UnmovedMails)
	return &c
}

func (e *emailConfig) title() string {
	if len(e.BotAddresses) > 0 {
		return e.BotAddresses[0]
	}
	return e.AccountAddress
}

func (e *emailConfig) show(c *Channel) {
	c.Email = &EmailInfo{Provider: e.Provider, MailAccountID: e.MailAccountID, DataCenter: e.DataCenter, AccountAddress: e.AccountAddress,
		BotAddresses: domain.NonNil(e.BotAddresses), MatchAll: e.MatchAll, WatchFolder: e.WatchFolder, Folder: e.Folder,
		Move: e.Move, PollSeconds: e.PollSeconds, AllowedSenders: domain.NonNil(e.AllowedSenders), ClientID: e.ClientID,
		ClientSecretSecret: e.ClientSecretSecret, RefreshTokenSecret: e.RefreshTokenSecret, MovedAtStart: e.MovedAtStart,
		Delivered: e.Delivered, Skipped: e.Skipped, LastSkippedFrom: domain.StrPtr(e.LastSkipped),
		FromAddress: domain.StrPtr(e.FromAddress), FromNote: domain.StrPtr(e.fromNote())}
}

// fromNote says where mail from the bot comes from, when that needs a word.
func (e *emailConfig) fromNote() string {
	switch {
	case e.FromAddress == "":
		return ""
	case e.Provider == ProviderAccount:
		if a := e.answersTo(); a != "" {
			return "Mail from the bot is sent from " + e.FromAddress + ". Answers to it come back to " + a + "."
		}
		return ""
	case e.FromBot:
		return "Mail from the bot is sent from " + e.FromAddress + "."
	}
	return "Zoho does not let this account send from the bot address, so mail from the bot is sent from " + e.FromAddress +
		". Add the bot address as an alias in Zoho Mail to send from it (the Zoho API cannot set Reply-To)."
}

// setText writes a text that was given, without the space around it.
func setText(dst, v *string) {
	if v != nil {
		*dst = strings.TrimSpace(*v)
	}
}

// merge takes over what in sets. What was read stays, unless this is another
// mailbox.
func (e *emailConfig) merge(in *EmailInput) {
	old := *e
	set(&e.Provider, in.Provider)
	if e.Provider == "" {
		e.Provider = ProviderZoho
	}
	if old.Provider == "" {
		// In a mailbox of the user mail moves only when they say so.
		e.Move = e.Provider != ProviderAccount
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
	if e.Provider == ProviderAccount {
		setText(&e.MailAccountID, in.MailAccountID)
	} else {
		e.mergeZoho(in)
	}
	if e.otherMailbox(old) {
		e.startAnew()
	}
	if e.otherMailbox(old) || !e.Move {
		e.Unmoved, e.UnmovedMails = nil, nil
	}
}

// startAnew makes the next look the first one.
func (e *emailConfig) startAnew() {
	e.Primed, e.Seen, e.Watermark, e.MovedAtStart, e.Cursor = false, nil, 0, nil, mailbox.Cursor{}
}

func (e *emailConfig) otherMailbox(old emailConfig) bool {
	return old.AccountAddress != e.AccountAddress || old.MailAccountID != e.MailAccountID || old.DataCenter != e.DataCenter || old.APIURL != e.APIURL ||
		!strings.EqualFold(old.WatchFolder, e.WatchFolder)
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

// check tries the setup with the provider.
func (e *emailConfig) check(ctx context.Context, s *Service, _ string, all Input) (setup, error) {
	in, old := all.Email, *e
	switch {
	case in == nil:
		return setup{}, nil
	case in.Provider != nil && e.Provider != "" && *in.Provider != e.Provider:
		return setup{}, httpx.Invalid("A channel cannot change to another kind of mailbox.", "Remove it and add a new one.")
	}
	e.merge(in)
	switch {
	case e.Provider != ProviderAccount && e.Provider != ProviderZoho:
		return setup{}, httpx.Invalid("Unknown kind of mailbox. Use account or zoho.", "")
	case len(e.BotAddresses) == 0 && !e.MatchAll:
		return setup{}, httpx.Invalid("Enter the bot's address (the address mail for the bot is sent to).", "Or let every mail in the folder go to the bot.")
	case e.Move && strings.EqualFold(strings.Trim(e.Folder, "/"), strings.Trim(e.WatchFolder, "/")):
		return setup{}, httpx.Invalid("The bot's folder must differ from the watched folder.", "")
	case e.Provider == ProviderAccount:
		return s.checkMailAccount(ctx, e, in, old)
	}
	return s.checkZoho(ctx, e, in, old)
}

// mailState is what the runner of a mail channel, "Check now" and the tools
// share.
type mailState struct {
	poll  sync.Mutex // one check at a time
	token zohoToken
}

func (s *Service) mailState(id string) *mailState {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mail[id]
	if m == nil {
		m = &mailState{}
		s.mail[id] = m
	}
	return m
}

// run polls the mailbox until ctx ends. Zoho has no push for new
// mail, so it lists the watched folder every PollSeconds. A mail account
// kicks when mail has come in.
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
		case errors.Is(err, errZohoSignIn):
			// Nothing works until the user signs in again (a new code).
			wait = time.Hour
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

// signInProblem is what the user must do when the mailbox does not take the
// stored sign-in any more; "" for all other errors.
func signInProblem(err error) string {
	switch {
	case errors.Is(err, mailbox.ErrSignIn):
		return "The mail server does not accept the password any more. Enter it again in Settings › Connections."
	case errors.Is(err, errZohoSignIn):
		return "Sign in again: Zoho no longer accepts the stored sign-in. Make a new code in the Zoho API Console and paste it."
	}
	return ""
}

// checkEmail runs one poll and records the outcome as the channel status.
func (s *Service) checkEmail(ctx context.Context, id string) error {
	err := s.pollEmail(ctx, id)
	switch again := signInProblem(err); {
	case ctx.Err() != nil: // the runner ends; the next one says how it is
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
	state := s.mailState(id)
	state.poll.Lock()
	defer state.poll.Unlock()
	if r, ok := s.get(id); ok && r.Email.Provider == ProviderAccount {
		return s.pollAccount(ctx, r)
	}
	return s.pollZoho(ctx, id)
}

func (e *emailConfig) test(ctx context.Context, s *Service, r record) (ok bool, message string) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.checkEmail(ctx, r.ID); err != nil {
		return false, cmp.Or(signInProblem(err), err.Error())
	}
	message = "The mailbox was checked."
	if r, ok := s.get(r.ID); ok && domain.Deref(r.Email.MovedAtStart) > 0 {
		mails := "1 mail"
		if n := *r.Email.MovedAtStart; n > 1 {
			mails = fmt.Sprintf("%d mails", n)
		}
		message += " Already there, and moved to " + r.Email.Folder + " without delivery: " + mails + "."
	}
	return true, message
}

// --- one mail ---

// Why a mail for the bot is not delivered.
const (
	skipSender  = "the sender is not on the list"
	skipForged  = "the mail server says that it does not come from this address"
	skipAuto    = "it is an automatic answer"
	skipSenders = "it names no sender, or several"
)

// skipped tells the user of the last mail that the bot did not get.
func (e *emailConfig) skipped() string {
	if e.LastSkipped == "" {
		return ""
	}
	return fmt.Sprintf("Mail from %s was not delivered: %s.", e.LastSkipped, cmp.Or(e.SkipReason, skipSender))
}

// handled notes that a mail for the bot is done, before it moves and also when
// the runner is stopped just now: what goes wrong from here on must not bring
// the mail to the bot a second time. skip says why it was not delivered.
func (s *Service) handled(ctx context.Context, id, key, from, skip string, toMove func(e *emailConfig)) error {
	_, err := s.update(context.WithoutCancel(ctx), id, true, func(r *record) bool {
		e := r.Email
		e.see(key)
		if e.Move {
			toMove(e)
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

// moveMails moves what was handled to the bot's folder. A mail leaves the
// watched folder only after it was delivered: else a failure in between would
// lose it. What could not be moved is tried again at the next look. list is
// where the provider keeps these mails.
func moveMails[T comparable](ctx context.Context, s *Service, id string, list func(e *emailConfig) *[]T, move func(e *emailConfig, mail T) error) error {
	r, ok := s.get(id)
	if !ok {
		return nil
	}
	for _, m := range *list(r.Email) {
		if err := move(r.Email, m); err != nil {
			return err
		}
		if _, err := s.update(ctx, id, false, func(r *record) bool {
			l := list(r.Email)
			*l = slices.DeleteFunc(*l, func(x T) bool { return x == m })
			return true
		}); err != nil {
			return err
		}
	}
	return nil
}

// maxMailAttachment and maxMailAttachments bound what one mail brings in.
const (
	maxMailAttachment  = 25 << 20
	maxMailAttachments = 50 << 20
	maxMailText        = 100_000
)

// mailContent is a mail as the bot gets it.
type mailContent struct {
	text  string
	cut   bool // the provider gave only the beginning
	files []domain.AttachmentRef
	notes []string // what is missing
}

// mailFile is a file of a mail that is still at the provider.
type mailFile struct {
	name, mimeType string
	size           int64 // 0 = not known
	load           func(limit int64) ([]byte, error)
}

// takeFiles brings in the files of a mail. An error means that the whole mail
// must come later.
func (s *Service) takeFiles(ctx context.Context, m *mailContent, files []mailFile) error {
	left := int64(maxMailAttachments)
	for _, f := range files {
		name, limit := domain.Truncate(f.name, 120), min(maxMailAttachment, left)
		data, err := []byte(nil), mailbox.ErrTooBig
		if f.size <= limit {
			data, err = f.load(limit)
		}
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
	return ctx.Err() // a file that was not stored for that reason is not lost
}

// deliverMail puts a mail into the bot's thread.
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
