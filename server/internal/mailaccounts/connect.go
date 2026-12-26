package mailaccounts

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/store"
)

// ErrorCode tells the app which part of the form an error is about.
type ErrorCode string

// The codes of a UserError.
const (
	CodeAddress     ErrorCode = "address"
	CodePassword    ErrorCode = "password"
	CodeServers     ErrorCode = "servers"
	CodeSending     ErrorCode = "sending"
	CodeMicrosoft   ErrorCode = "microsoft"
	CodeUnsupported ErrorCode = "unsupported"
	CodeInvalid     ErrorCode = "invalid_input"
	// CodeAdminApproval: the organization lets only an administrator approve
	// programs that read mail. That is the rule at Microsoft unless the
	// organization chose another one.
	CodeAdminApproval ErrorCode = "admin_approval"
)

// UserError is something the user can put right.
type UserError struct {
	Code ErrorCode
	Msg  string
	Hint string
}

func (e *UserError) Error() string { return e.Msg }

func bad(code ErrorCode, hint, format string, a ...any) error {
	return &UserError{Code: code, Msg: fmt.Sprintf(format, a...), Hint: hint}
}

// Lookup is what Acorn finds out about an address before the password.
type Lookup struct {
	Address string `json:"address"`
	// Provider names the service ("Gmail", "Firma Mail").
	Provider string `json:"provider"`
	// Found is false when the servers are only a guess.
	Found bool   `json:"found"`
	Auth  string `json:"auth"`
	// PasswordURL and Steps lead to an app password; Note is one more hint.
	PasswordURL string            `json:"passwordUrl,omitempty"`
	Steps       []string          `json:"steps,omitempty"`
	Note        string            `json:"note,omitempty"`
	User        string            `json:"user,omitempty"`
	IMAP        domain.MailServer `json:"imap"`
	SMTP        domain.MailServer `json:"smtp"`
	// Problem says why the address cannot be added, or what is missing.
	Problem string `json:"problem,omitempty"`
	// AdminURL is where an administrator of the organization approves Acorn.
	AdminURL string `json:"adminUrl,omitempty"`
	// Existing is the account when the address is there already.
	Existing string `json:"existing,omitempty"`
}

func checkAddress(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if _, err := mailbox.EnvelopeAddress(addr); err != nil {
		return "", bad(CodeAddress, "", "Enter the whole mail address, like anna@example.com.")
	}
	return addr, nil
}

// Lookup finds the servers of an address and what the user needs for it.
func (s *Service) Lookup(ctx context.Context, address string) (Lookup, error) {
	address, err := checkAddress(address)
	if err != nil {
		return Lookup{}, err
	}
	f := s.Finder.Find(ctx, address)
	p := f.Provider
	l := Lookup{Address: address, Provider: p.Name, Found: f.From != "", Auth: domain.MailAuthPassword, PasswordURL: p.PasswordURL, Steps: p.Steps, Note: p.Note,
		User: f.User, IMAP: f.IMAP, SMTP: f.SMTP, Problem: p.Unsupported}
	if p.Auth == domain.MailAuthMicrosoft {
		l.Auth = domain.MailAuthMicrosoft
		if s.ms.clientID(ctx) == "" {
			l.Problem = microsoftMissing
		}
		l.AdminURL = s.ms.adminURL(ctx, address)
	}
	old, _, err := s.known(ctx, address)
	l.Existing = old.ID
	return l, err
}

// known finds the account of an address.
func (s *Service) known(ctx context.Context, address string) (domain.MailAccount, bool, error) {
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return domain.MailAccount{}, false, err
	}
	i := slices.IndexFunc(all, func(a domain.MailAccount) bool { return strings.EqualFold(a.Address, address) })
	if i < 0 {
		return domain.MailAccount{}, false, nil
	}
	return all[i], true, nil
}

// Input adds an account or changes one. Fields that are nil stay as they are.
type Input struct {
	Address  *string            `json:"address"`
	Name     *string            `json:"name"`
	FromName *string            `json:"fromName"`
	User     *string            `json:"user"`
	Password *string            `json:"password"`
	IMAP     *domain.MailServer `json:"imap"`
	SMTP     *domain.MailServer `json:"smtp"`
	// Sending: "on" (default) or "off" for reading only.
	Sending *string   `json:"sending"`
	BotIDs  *[]string `json:"botIds"`
}

func checkServer(m domain.MailServer, what string) (domain.MailServer, error) {
	m.Host = strings.ToLower(strings.TrimSpace(m.Host))
	if m.Host == "" || strings.ContainsAny(m.Host, " /@") {
		return m, bad(CodeServers, "", "Enter the server for %s, like mail.example.com.", what)
	}
	if m.Port < 1 || m.Port > 65535 {
		return m, bad(CodeServers, "", "The port of the server for %s is not valid.", what)
	}
	switch m.Security {
	case domain.MailTLS, domain.MailStartTLS:
	case domain.MailPlain:
		if ip := net.ParseIP(m.Host); m.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return m, bad(CodeServers, "", "Acorn only sends a password over an encrypted connection.")
		}
	case "":
		m.Security = domain.MailTLS
		if m.Port == 143 || m.Port == 587 {
			m.Security = domain.MailStartTLS
		}
	default:
		return m, bad(CodeServers, "", "The security of the server for %s must be \"tls\" or \"starttls\".", what)
	}
	return m, nil
}

func (s *Service) checkBots(ctx context.Context, ids []string) ([]string, error) {
	out := []string{}
	for _, id := range ids {
		if slices.Contains(out, id) {
			continue
		}
		if b, err := s.Store.Bot(ctx, id); err != nil || b.ID != id {
			return nil, bad(CodeInvalid, "", "One of the bots is not there any more.")
		}
		out = append(out, id)
	}
	return out, nil
}

func trim(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// Add signs in to a mailbox and keeps it. The same address again renews the
// account that is there, so that its triggers and bots go on.
func (s *Service) Add(ctx context.Context, in Input) (domain.MailAccount, error) {
	var a domain.MailAccount
	address, err := checkAddress(trim(in.Address))
	if err != nil {
		return a, err
	}
	pw := strings.TrimSpace(domain.Deref(in.Password))
	if pw == "" {
		return a, bad(CodePassword, "", "Enter the password.")
	}
	f := s.find(ctx, address, in)
	if f.Provider.Unsupported != "" && in.IMAP == nil {
		return a, bad(CodeUnsupported, "", "%s", f.Provider.Unsupported)
	}
	if f.Provider.Auth == domain.MailAuthMicrosoft {
		return a, bad(CodeMicrosoft, "Choose Sign in with Microsoft.", "Microsoft takes no password from other programs. Sign in in the browser instead.")
	}
	if a, err = s.accountFor(ctx, address); err != nil {
		return a, err
	}
	a.Auth, a.User, a.Sending = domain.MailAuthPassword, f.User, domain.MailSendingOn
	if u := trim(in.User); u != "" && !strings.EqualFold(u, address) {
		a.User = u
	}
	set, err := s.settings(ctx, in)
	if err != nil {
		return a, err
	}
	set(&a)
	if pw, err = s.try(ctx, &a, pw, f); err != nil {
		return a, err
	}
	a.Hint = store.ValueHint(pw)
	return s.keep(ctx, a, []byte(pw), set)
}

// accountFor returns the account of an address, or a new one that is not
// stored yet.
func (s *Service) accountFor(ctx context.Context, address string) (domain.MailAccount, error) {
	a, ok, err := s.known(ctx, address)
	if err == nil && !ok {
		a = domain.MailAccount{ID: domain.NewID(), Address: address, BotIDs: []string{}, CreatedAt: s.Now()}
	}
	return a, err
}

// find skips the search when both servers are given.
func (s *Service) find(ctx context.Context, address string, in Input) mailbox.Setup {
	if in.IMAP != nil && in.SMTP != nil {
		p, _ := mailbox.ByHost(in.IMAP.Host)
		return mailbox.Setup{Provider: p, IMAP: *in.IMAP, SMTP: *in.SMTP, From: "user"}
	}
	f := s.Finder.Find(ctx, address)
	if in.IMAP != nil {
		f.IMAP, f.From = *in.IMAP, "user"
		f.Provider, _ = mailbox.ByHost(in.IMAP.Host)
	}
	if in.SMTP != nil {
		f.SMTP = *in.SMTP
	}
	return f
}

// Update changes an account. New servers and passwords are tried first; when
// they do not work nothing is changed.
func (s *Service) Update(ctx context.Context, id string, in Input) (domain.MailAccount, error) {
	a, err := s.Store.MailAccount(ctx, id)
	if err != nil {
		return a, err
	}
	if in.Address != nil && !strings.EqualFold(trim(in.Address), a.Address) {
		return a, bad(CodeAddress, "", "The address of an account cannot be changed. Add the new address instead.")
	}
	set, err := s.settings(ctx, in)
	if err != nil {
		return a, err
	}
	servers := in.IMAP != nil || in.SMTP != nil || in.User != nil
	if a.Auth == domain.MailAuthMicrosoft {
		if servers || in.Password != nil {
			return a, bad(CodeMicrosoft, "", "This account signs in at Microsoft. Choose Sign in again.")
		}
		if domain.Deref(in.Sending) == domain.MailSendingOn {
			_, out, err := s.credentials(ctx, a)
			if err == nil {
				err = mailbox.CheckSMTP(ctx, out)
			}
			if err != nil {
				return a, bad(CodeSending, "", "%s", noSending(a.Address, err))
			}
		}
		return s.change(ctx, id, nil, set)
	}
	pw := strings.TrimSpace(domain.Deref(in.Password))
	entered := pw != ""
	if !entered && !servers && in.Sending == nil {
		return s.change(ctx, id, nil, set)
	}
	if !entered {
		b, err := s.Store.MailSecret(ctx, id)
		if err != nil {
			return a, bad(CodePassword, "", "Enter the password again; the stored one cannot be read.")
		}
		pw = string(b)
	}
	p, _ := mailbox.ByHost(a.IMAP.Host)
	f := mailbox.Setup{Provider: p, IMAP: a.IMAP, SMTP: a.SMTP, From: "user"}
	if in.IMAP != nil {
		f.IMAP = *in.IMAP
	}
	if in.SMTP != nil {
		f.SMTP = *in.SMTP
	}
	if in.User != nil {
		if a.User = trim(in.User); strings.EqualFold(a.User, a.Address) {
			a.User = ""
		}
	}
	was := a.Sending
	set(&a)
	if pw, err = s.try(ctx, &a, pw, f); err != nil {
		return a, err
	}
	var secret []byte
	if entered {
		secret, a.Hint = []byte(pw), store.ValueHint(pw)
	}
	a, err = s.change(ctx, id, secret, func(cur *domain.MailAccount) {
		if !entered && cur.Auth != domain.MailAuthPassword {
			set(cur) // it signs in at Microsoft by now: a password is of no use
			return
		}
		sending, hint := cur.Sending, cur.Hint
		signedIn(cur, a)
		if sending != was {
			cur.Sending = sending // switched in the meantime
		}
		if !entered {
			cur.Hint = hint // the stored password stays; it can be a newer one
		}
		set(cur)
	})
	if err == nil && !entered {
		s.restart(id) // the servers can be others
	}
	return a, err
}

// settings checks the plain settings of an input and returns what sets them.
func (s *Service) settings(ctx context.Context, in Input) (func(a *domain.MailAccount), error) {
	var bots []string
	if in.BotIDs != nil {
		var err error
		if bots, err = s.checkBots(ctx, *in.BotIDs); err != nil {
			return nil, err
		}
	}
	if in.Sending != nil && *in.Sending != domain.MailSendingOn && *in.Sending != domain.MailSendingOff {
		return nil, bad(CodeInvalid, "", "sending must be \"on\" or \"off\".")
	}
	return func(a *domain.MailAccount) {
		if in.Name != nil {
			a.Name = domain.Truncate(trim(in.Name), 60)
		}
		if in.FromName != nil {
			a.FromName = domain.Truncate(strings.Join(strings.Fields(trim(in.FromName)), " "), 80)
		}
		if in.BotIDs != nil {
			a.BotIDs = bots
		}
		if in.Sending != nil {
			a.Sending = *in.Sending
		}
	}, nil
}

// signedIn takes over what a sign-in that worked has found out.
func signedIn(cur *domain.MailAccount, a domain.MailAccount) {
	cur.Auth, cur.User, cur.Hint, cur.IMAP, cur.SMTP, cur.Sending = a.Auth, a.User, a.Hint, a.IMAP, a.SMTP, a.Sending
}

// keep stores an account after a sign-in, new or known. secret is its
// password or token.
func (s *Service) keep(ctx context.Context, a domain.MailAccount, secret []byte, set func(*domain.MailAccount)) (domain.MailAccount, error) {
	known, err := s.change(ctx, a.ID, secret, func(cur *domain.MailAccount) { signedIn(cur, a); set(cur) })
	if !errors.Is(err, store.ErrNotFound) {
		return known, err
	}
	set(&a)
	a.UpdatedAt = s.Now()
	if err := s.Store.SaveMailAccount(ctx, a, secret); err != nil {
		return a, err
	}
	s.changed(ctx, a.ID, true)
	return a, nil
}

// change sets something in a stored account, and its password or token when
// secret is not nil. A sign-in before it takes a while, so set must only touch
// what the call is about.
func (s *Service) change(ctx context.Context, id string, secret []byte, set func(*domain.MailAccount)) (domain.MailAccount, error) {
	unlock := func() {}
	if secret != nil {
		unlock = s.ms.lock(id)
	}
	a, err := s.Store.UpdateMailAccount(ctx, id, secret, func(a *domain.MailAccount) error {
		set(a)
		a.UpdatedAt = s.Now()
		return nil
	})
	unlock() // before the worker restarts: it may wait for the lock
	if err == nil {
		s.changed(ctx, id, secret != nil)
	}
	return a, err
}

// changed tells the worker and the apps about new settings.
func (s *Service) changed(ctx context.Context, id string, newSignIn bool) {
	if newSignIn {
		s.clearTold(ctx, id)
		s.restart(id)
	} else if w := s.worker(id); w != nil {
		w.look()
	}
	s.publish(ctx)
}

// try signs in to both servers.
func (s *Service) try(ctx context.Context, a *domain.MailAccount, pw string, f mailbox.Setup) (string, error) {
	var err error
	if a.IMAP, err = checkServer(f.IMAP, "reading"); err != nil {
		return pw, err
	}
	p := f.Provider
	if p.PasswordURL != "" {
		// App passwords are shown in groups with spaces.
		if short := strings.ReplaceAll(pw, " ", ""); len(short) == 16 {
			pw = short
		}
	}
	for _, user := range p.Logins(a.Address, a.User) {
		in := at(*a, a.IMAP)
		in.User, in.Password = user, pw
		var c *mailbox.Conn
		if c, err = mailbox.Dial(ctx, in); err == nil {
			c.Close()
			if a.User = user; user == a.Address {
				a.User = ""
			}
			break
		}
		if !errors.Is(err, mailbox.ErrSignIn) {
			break
		}
	}
	if err != nil {
		return pw, signInError(err, p, a.IMAP, f.From)
	}
	if a.Sending == domain.MailSendingOff {
		if a.SMTP, err = checkServer(f.SMTP, "sending"); err != nil {
			a.SMTP = domain.MailServer{}
		}
		return pw, nil
	}
	if a.SMTP, err = checkServer(f.SMTP, "sending"); err != nil {
		return pw, err
	}
	out := at(*a, a.SMTP)
	out.Password = pw
	if err := checkSending(ctx, out); err != nil {
		const hint = "Check the server for sending, or add the mailbox for reading only."
		if errors.Is(err, mailbox.ErrSignIn) {
			return pw, bad(CodeSending, hint, "Reading works, but the server for sending (%s) does not accept the sign-in.", a.SMTP.Host)
		}
		return pw, bad(CodeSending, hint, "Reading works, but sending does not: %s", plainError(err))
	}
	a.Sending = domain.MailSendingOn
	return pw, nil
}

// senders are the ways to sign in for sending: the login of the mailbox, then
// the address, which some providers want here.
func senders(a mailbox.Account) []mailbox.Account {
	out := []mailbox.Account{a}
	if a.User != "" && a.User != a.Address {
		b := a
		b.User = a.Address
		out = append(out, b)
	}
	return out
}

func checkSending(ctx context.Context, a mailbox.Account) (err error) {
	for _, x := range senders(a) {
		if err = mailbox.CheckSMTP(ctx, x); !errors.Is(err, mailbox.ErrSignIn) {
			return err
		}
	}
	return err
}

func signInError(err error, p mailbox.Provider, srv domain.MailServer, from string) error {
	switch {
	case errors.Is(err, mailbox.ErrSignIn) && p.PasswordURL != "":
		return bad(CodePassword, "Make an app password and paste it here.", "%s does not accept this password. It needs an app password, not the one you sign in with.", p.Name)
	case errors.Is(err, mailbox.ErrSignIn) && p.Note != "":
		return bad(CodePassword, p.Note, "%s does not accept this sign-in.", p.Name)
	case errors.Is(err, mailbox.ErrSignIn):
		return bad(CodePassword, "Some providers want another user name; you can enter it under Server.", "The mail server does not accept this name or password.")
	case errors.Is(err, mailbox.ErrBusy):
		return bad(CodeServers, "Wait a moment and try again.", "%s", plainError(err))
	case from == "":
		return bad(CodeServers, "Your provider calls it the IMAP server.", "Acorn could not find the mail server of this address. Enter it under Server.")
	case errors.Is(err, context.DeadlineExceeded):
		return bad(CodeServers, "Check the server, or try again.", "The mail server %s does not answer.", srv.Host)
	}
	return bad(CodeServers, "Check the server and the port.", "%s", plainError(err))
}

var errUnchanged = errors.New("nothing to change")

// setSending changes how an account sends, if it is still as it was.
func (s *Service) setSending(ctx context.Context, id, from, to string) {
	_, err := s.Store.UpdateMailAccount(ctx, id, nil, func(a *domain.MailAccount) error {
		if a.Sending != from {
			return errUnchanged
		}
		a.Sending = to
		return nil
	})
	if err == nil {
		s.publish(ctx)
	}
}

// setUpSending looks whether an account that could not send can do it by now:
// an administrator can switch it on at Microsoft. Until it works, the account
// only reads.
func (s *Service) setUpSending(ctx context.Context, a domain.MailAccount) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	_, out, err := s.credentials(ctx, a)
	if err != nil {
		return
	}
	switch err := checkSending(ctx, out); {
	case err == nil:
		s.setSending(ctx, a.ID, a.Sending, domain.MailSendingOn)
	case errors.Is(err, mailbox.ErrSwitchedOff):
		s.setSending(ctx, a.ID, domain.MailSendingUnknown, domain.MailSendingBlocked)
	}
}

// Delete forgets an account, its password and its copy. The account goes
// first: a call that comes while its worker ends must not start a new one.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.Store.DeleteMailAccount(ctx, id); err != nil {
		return err
	}
	s.stopWorker(id)
	s.clearTold(ctx, id)
	err := s.copy.forget(ctx, id)
	s.publish(ctx)
	return err
}

// Check tries the connection now and returns how the account does.
func (s *Service) Check(ctx context.Context, id string) (Status, error) {
	if _, err := s.Store.MailAccount(ctx, id); err != nil {
		return Status{}, err
	}
	s.restart(id)
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	_ = s.with(ctx, id, func(*mailbox.Conn) error { return nil })
	if w := s.worker(id); w != nil {
		return w.state(), nil
	}
	return Status{State: StateOffline}, nil
}

// SetKeepDays changes how far back the copy goes.
func (s *Service) SetKeepDays(ctx context.Context, days int) error {
	if !slices.Contains(KeepChoices, days) {
		return bad(CodeInvalid, "", "Choose 30, 90, 180 or 365 days.")
	}
	if err := s.Store.SetSetting(ctx, settingKeepDays, fmt.Sprint(days)); err != nil {
		return err
	}
	s.mu.Lock()
	for _, w := range s.workers {
		w.look()
	}
	s.mu.Unlock()
	s.publish(ctx)
	return nil
}

// AccountView is an account with how it does.
type AccountView struct {
	domain.MailAccount
	Provider string `json:"provider,omitempty"`
	Status   Status `json:"status"`
	// Mails is how many mails the copy has.
	Mails int `json:"mails"`
}

// Overview is all the app shows in Settings › Connections.
type Overview struct {
	Accounts    []AccountView `json:"accounts"`
	KeepDays    int           `json:"keepDays"`
	KeepChoices []int         `json:"keepChoices"`
	Microsoft   MicrosoftView `json:"microsoft"`
	// Channels tells the apps that an email channel can use these accounts.
	Channels bool `json:"channels"`
}

// Overview lists the accounts.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	ov := Overview{Accounts: []AccountView{}, KeepDays: s.KeepDays(ctx), KeepChoices: KeepChoices, Microsoft: s.ms.view(ctx), Channels: true}
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return ov, err
	}
	bots, err := s.Store.Bots(ctx)
	if err != nil {
		return ov, err
	}
	for _, a := range all {
		ov.Accounts = append(ov.Accounts, s.view(ctx, a, bots))
	}
	return ov, nil
}

func (s *Service) view(ctx context.Context, a domain.MailAccount, bots []domain.Bot) AccountView {
	a.BotIDs = slices.DeleteFunc(slices.Clone(a.BotIDs), func(id string) bool { // bots in the trash
		return !slices.ContainsFunc(bots, func(b domain.Bot) bool { return b.ID == id })
	})
	v := AccountView{MailAccount: a, Status: s.status(a.ID)}
	if a.Auth == domain.MailAuthMicrosoft {
		if v.Provider = "Microsoft 365"; personal(a.Address) {
			v.Provider = "Outlook.com"
		}
	} else if p, ok := mailbox.ByHost(a.IMAP.Host); ok {
		v.Provider = p.Name
	}
	if copied(a) {
		v.Mails = s.copy.state(ctx, a.ID).Mails
	}
	return v
}

// View returns one account as the app shows it.
func (s *Service) View(ctx context.Context, id string) (AccountView, error) {
	a, err := s.Store.MailAccount(ctx, id)
	if err != nil {
		return AccountView{}, err
	}
	bots, err := s.Store.Bots(ctx)
	return s.view(ctx, a, bots), err
}
