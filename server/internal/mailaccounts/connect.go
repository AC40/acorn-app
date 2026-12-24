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

// UserError is something the user can put right. Code tells the app which
// part of the form it is about.
type UserError struct {
	Code string // "address", "password", "servers", "sending", "microsoft", "unsupported", "invalid"
	Msg  string
	Hint string
}

func (e *UserError) Error() string { return e.Msg }

func bad(code, hint, format string, a ...any) error {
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
		return "", bad("address", "", "Enter the whole mail address, like anna@example.com.")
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
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return l, err
	}
	for _, a := range all {
		if strings.EqualFold(a.Address, address) {
			l.Existing = a.ID
		}
	}
	return l, nil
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
		return m, bad("servers", "", "Enter the server for %s, like mail.example.com.", what)
	}
	if m.Port < 1 || m.Port > 65535 {
		return m, bad("servers", "", "The port of the server for %s is not valid.", what)
	}
	switch m.Security {
	case domain.MailTLS, domain.MailStartTLS:
	case domain.MailPlain:
		if ip := net.ParseIP(m.Host); m.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return m, bad("servers", "", "Acorn only sends a password over an encrypted connection.")
		}
	case "":
		m.Security = domain.MailTLS
		if m.Port == 143 || m.Port == 587 {
			m.Security = domain.MailStartTLS
		}
	default:
		return m, bad("servers", "", "The security of the server for %s must be \"tls\" or \"starttls\".", what)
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
			return nil, bad("invalid", "", "One of the bots is not there any more.")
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
		return a, bad("password", "", "Enter the password.")
	}
	f := s.find(ctx, address, in)
	if f.Provider.Unsupported != "" && in.IMAP == nil {
		return a, bad("unsupported", "", "%s", f.Provider.Unsupported)
	}
	if f.Provider.Auth == domain.MailAuthMicrosoft {
		return a, bad("microsoft", "Choose Sign in with Microsoft.", "Microsoft takes no password from other programs. Sign in in the browser instead.")
	}
	a = domain.MailAccount{ID: domain.NewID(), Address: address, Auth: domain.MailAuthPassword, IMAP: f.IMAP, SMTP: f.SMTP, User: f.User,
		Sending: domain.MailSendingOn, BotIDs: []string{}, CreatedAt: s.Now()}
	if u := trim(in.User); u != "" && !strings.EqualFold(u, address) {
		a.User = u
	}
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return a, err
	}
	for _, old := range all {
		if strings.EqualFold(old.Address, address) {
			a.ID, a.CreatedAt, a.BotIDs, a.Name, a.FromName = old.ID, old.CreatedAt, old.BotIDs, old.Name, old.FromName
		}
	}
	return s.save(ctx, a, in, pw, f)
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
		return a, bad("address", "", "The address of an account cannot be changed. Add the new address instead.")
	}
	p, _ := mailbox.ByHost(a.IMAP.Host)
	pw := ""
	if a.Auth == domain.MailAuthPassword {
		if pw = strings.TrimSpace(domain.Deref(in.Password)); pw == "" && (in.IMAP != nil || in.SMTP != nil || in.User != nil || in.Sending != nil) {
			b, err := s.Store.MailSecret(ctx, id)
			if err != nil {
				return a, bad("password", "", "Enter the password again; the stored one cannot be read.")
			}
			pw = string(b)
		}
	} else if in.Password != nil || in.IMAP != nil || in.SMTP != nil || in.User != nil {
		return a, bad("microsoft", "", "This account signs in at Microsoft. Choose Sign in again.")
	}
	if in.User != nil {
		if a.User = trim(in.User); strings.EqualFold(a.User, a.Address) {
			a.User = ""
		}
	}
	f := mailbox.Setup{Provider: p, IMAP: a.IMAP, SMTP: a.SMTP, From: "user"}
	if in.IMAP != nil {
		f.IMAP = *in.IMAP
	}
	if in.SMTP != nil {
		f.SMTP = *in.SMTP
	}
	return s.save(ctx, a, in, pw, f)
}

// save takes over the plain settings, tries the sign-ins when there is a
// password to try, and stores the account.
func (s *Service) save(ctx context.Context, a domain.MailAccount, in Input, pw string, f mailbox.Setup) (domain.MailAccount, error) {
	if in.Name != nil {
		a.Name = domain.Truncate(trim(in.Name), 60)
	}
	if in.FromName != nil {
		a.FromName = domain.Truncate(strings.Join(strings.Fields(trim(in.FromName)), " "), 80)
	}
	if in.BotIDs != nil {
		ids, err := s.checkBots(ctx, *in.BotIDs)
		if err != nil {
			return a, err
		}
		a.BotIDs = ids
	}
	if in.Sending != nil {
		switch *in.Sending {
		case domain.MailSendingOn, domain.MailSendingOff:
			a.Sending = *in.Sending
		default:
			return a, bad("invalid", "", "sending must be \"on\" or \"off\".")
		}
	}
	var secret []byte
	if pw != "" {
		var err error
		if pw, err = s.try(ctx, &a, pw, f); err != nil {
			return a, err
		}
		secret, a.Hint = []byte(pw), store.ValueHint(pw)
	}
	if in.Sending != nil && a.Sending == domain.MailSendingOn && a.Auth == domain.MailAuthMicrosoft {
		_, out, err := s.credentials(ctx, a)
		if err == nil {
			err = transportOf(a).CheckSending(ctx, out)
		}
		if err != nil {
			return a, bad("sending", "", "%s", noSending(a.Address, err))
		}
	}
	a.UpdatedAt = s.Now()
	if err := s.Store.SaveMailAccount(ctx, a, secret); err != nil {
		return a, err
	}
	if secret != nil {
		no := false
		s.told(ctx, a.ID, &no)
		s.restart(a.ID)
	} else if w := s.worker(a.ID); w != nil {
		w.look()
	}
	s.publish(ctx)
	return a, nil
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
		in := mailbox.Account{Address: a.Address, User: user, Password: pw, Host: a.IMAP.Host, Port: a.IMAP.Port, Security: a.IMAP.Security}
		var c box
		if c, err = transportOf(*a).Open(ctx, in); err == nil {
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
	out := mailbox.Account{Address: a.Address, User: a.User, Password: pw, Host: a.SMTP.Host, Port: a.SMTP.Port, Security: a.SMTP.Security}
	if err := checkSending(ctx, *a, out); err != nil {
		const hint = "Check the server for sending, or add the mailbox for reading only."
		if errors.Is(err, mailbox.ErrSignIn) {
			return pw, bad("sending", hint, "Reading works, but the server for sending (%s) does not accept the sign-in.", a.SMTP.Host)
		}
		return pw, bad("sending", hint, "Reading works, but sending does not: %s", plainError(err))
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

func checkSending(ctx context.Context, acc domain.MailAccount, a mailbox.Account) (err error) {
	for _, x := range senders(a) {
		if err = transportOf(acc).CheckSending(ctx, x); !errors.Is(err, mailbox.ErrSignIn) {
			return err
		}
	}
	return err
}

func signInError(err error, p mailbox.Provider, srv domain.MailServer, from string) error {
	switch {
	case errors.Is(err, mailbox.ErrSignIn) && p.PasswordURL != "":
		return bad("password", "Make an app password and paste it here.", "%s does not accept this password. It needs an app password, not the one you sign in with.", p.Name)
	case errors.Is(err, mailbox.ErrSignIn) && p.Note != "":
		return bad("password", p.Note, "%s does not accept this sign-in.", p.Name)
	case errors.Is(err, mailbox.ErrSignIn):
		return bad("password", "Some providers want another user name; you can enter it under Server.", "The mail server does not accept this name or password.")
	case errors.Is(err, mailbox.ErrBusy):
		return bad("servers", "Wait a moment and try again.", "%s", plainError(err))
	case from == "":
		return bad("servers", "Your provider calls it the IMAP server.", "Acorn could not find the mail server of this address. Enter it under Server.")
	case errors.Is(err, context.DeadlineExceeded):
		return bad("servers", "Check the server, or try again.", "The mail server %s does not answer.", srv.Host)
	}
	return bad("servers", "Check the server and the port.", "%s", plainError(err))
}

// setSending changes how an account sends, if it is still as it was.
func (s *Service) setSending(ctx context.Context, id, from, to string) {
	a, err := s.Store.MailAccount(ctx, id)
	if err != nil || a.Sending != from {
		return
	}
	if a.Sending = to; s.Store.SaveMailAccount(ctx, a, nil) == nil {
		s.publish(ctx)
	}
}

// setUpSending finds the server for sending of an account that a trigger
// used before Acorn could send, and looks whether Microsoft allows sending
// by now. Until it works, the account only reads.
func (s *Service) setUpSending(ctx context.Context, id string) {
	a, err := s.Store.MailAccount(ctx, id)
	if err != nil || a.Sending != domain.MailSendingUnknown && a.Sending != domain.MailSendingBlocked {
		return
	}
	was := a.Sending
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if a.SMTP.Host == "" {
		if p, ok := mailbox.ByHost(a.IMAP.Host); ok {
			a.SMTP = p.Outgoing()
		} else if f := s.Finder.Find(ctx, a.Address); f.IMAP.Host == a.IMAP.Host {
			a.SMTP = f.SMTP
		}
	}
	if a.SMTP.Host == "" {
		return
	}
	_, out, err := s.credentials(ctx, a)
	if err != nil {
		return
	}
	out.Host, out.Port, out.Security = a.SMTP.Host, a.SMTP.Port, a.SMTP.Security
	if err := checkSending(ctx, a, out); err != nil {
		if errors.Is(err, mailbox.ErrSwitchedOff) {
			s.setSending(ctx, id, domain.MailSendingUnknown, domain.MailSendingBlocked)
		}
		return // the user sees it and can set it up
	}
	cur, err := s.Store.MailAccount(ctx, id)
	if err != nil || cur.Sending != was || cur.SMTP.Host != "" && cur.SMTP != a.SMTP {
		return
	}
	cur.SMTP, cur.Sending = a.SMTP, domain.MailSendingOn
	if s.Store.SaveMailAccount(ctx, cur, nil) == nil {
		s.publish(ctx)
	}
}

// Delete forgets an account, its password and its copy.
func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Store.MailAccount(ctx, id); err != nil {
		return err
	}
	s.stopWorker(id)
	if err := s.Store.DeleteMailAccount(ctx, id); err != nil {
		return err
	}
	no := false
	s.told(ctx, id, &no)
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
	_ = s.with(ctx, id, func(box) error { return nil })
	if w := s.worker(id); w != nil {
		return w.state(), nil
	}
	return Status{State: StateOffline}, nil
}

// SetKeepDays changes how far back the copy goes.
func (s *Service) SetKeepDays(ctx context.Context, days int) error {
	if !slices.Contains(KeepChoices, days) {
		return bad("invalid", "", "Choose 30, 90, 180 or 365 days.")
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
}

// Overview lists the accounts.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	ov := Overview{Accounts: []AccountView{}, KeepDays: s.KeepDays(ctx), KeepChoices: KeepChoices, Microsoft: s.ms.view(ctx)}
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
	v := AccountView{MailAccount: a, Status: Status{State: StateConnecting}}
	if a.Auth == domain.MailAuthMicrosoft {
		if v.Provider = "Microsoft 365"; personal(a.Address) {
			v.Provider = "Outlook.com"
		}
	} else if p, ok := mailbox.ByHost(a.IMAP.Host); ok {
		v.Provider = p.Name
	}
	if w := s.worker(a.ID); w != nil {
		v.Status = w.state()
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
