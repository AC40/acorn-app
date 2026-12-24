package mailaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"acorn/internal/domain"
	"acorn/internal/gateway"
	"acorn/internal/mailbox"
)

// Microsoft takes no password from other programs. The user signs in in the
// browser, and Acorn gets a token for reading over IMAP and sending over
// SMTP, and nothing else. For that Acorn must be known to Microsoft as an
// app; its id is not secret and is entered once.

const microsoftMissing = "Microsoft wants to know the program that reads the mail. Register Acorn once at Microsoft and enter the app ID in Settings › Connections, then you can add this address."

var microsoftScopes = []string{"https://outlook.office.com/IMAP.AccessAsUser.All", "https://outlook.office.com/SMTP.Send", "offline_access"}

const microsoftAuthority = "https://login.microsoftonline.com"

// CodeAdminApproval: the organization lets only an administrator approve
// programs that read mail. That is the rule at Microsoft unless the
// organization chose another one.
const CodeAdminApproval = "admin_approval"

type microsoft struct {
	s         *Service
	authority string
	mu        sync.Mutex
	pending   map[string]*pendingSignIn
	locks     map[string]*sync.Mutex // one refresh at a time for an account
}

type pendingSignIn struct {
	cfg      *oauth2.Config
	tenant   string
	verifier string
	address  string
	in       Input
	at       time.Time
}

// microsoftToken is what is kept, sealed.
type microsoftToken struct {
	ClientID string    `json:"clientId"`
	Tenant   string    `json:"tenant,omitempty"`
	Refresh  string    `json:"refresh"`
	Access   string    `json:"access"`
	Expiry   time.Time `json:"expiry"`
}

func newMicrosoft(s *Service) *microsoft {
	m := &microsoft{s: s, authority: microsoftAuthority, pending: map[string]*pendingSignIn{}, locks: map[string]*sync.Mutex{}}
	if v := os.Getenv("ACORN_MICROSOFT_AUTHORITY"); v != "" {
		m.authority = strings.TrimRight(v, "/")
	}
	return m
}

// MicrosoftView is what the app shows about the registration.
type MicrosoftView struct {
	Ready    bool   `json:"ready"`
	ClientID string `json:"clientId,omitempty"`
	// Tenant is the organization the app is registered for; empty = every
	// organization and personal accounts.
	Tenant string `json:"tenant,omitempty"`
	// Fixed: the id comes from the environment of the server.
	Fixed bool `json:"fixed,omitempty"`
	// Redirect is the address to enter at Microsoft.
	Redirect string `json:"redirect"`
}

// MicrosoftRedirect is entered at Microsoft as a "mobile and desktop" address.
// Microsoft leaves the port out of the comparison.
const MicrosoftRedirect = "http://localhost/oauth/callback"

func (m *microsoft) clientID(ctx context.Context) string {
	if v := strings.TrimSpace(os.Getenv("ACORN_MICROSOFT_CLIENT_ID")); v != "" {
		return v
	}
	v, _ := m.s.Store.Setting(ctx, settingMicrosoft)
	return v
}

// tenant is the organization whose accounts may sign in; empty = all.
func (m *microsoft) tenant(ctx context.Context) string {
	if v := strings.TrimSpace(os.Getenv("ACORN_MICROSOFT_TENANT")); v != "" {
		return v
	}
	if os.Getenv("ACORN_MICROSOFT_CLIENT_ID") != "" {
		return "" // a kept tenant belongs to a kept app id
	}
	v, _ := m.s.Store.Setting(ctx, settingTenant)
	return v
}

// personal reports an address at Outlook.com: there is no administrator.
func personal(address string) bool {
	p, known := mailbox.Guess(address)
	return known && p.Auth == domain.MailAuthMicrosoft
}

// adminURL is the page where an administrator approves Acorn for the whole
// organization of an address. Microsoft wants the organization by name here.
func (m *microsoft) adminURL(ctx context.Context, address string) string {
	id, tenant := m.clientID(ctx), m.tenant(ctx)
	if id == "" || personal(address) {
		return ""
	}
	if tenant == "" || tenant == "organizations" {
		tenant = strings.ToLower(address[strings.LastIndexByte(address, '@')+1:])
	}
	q := url.Values{"client_id": {id}, "scope": {strings.Join(microsoftScopes, " ")}, "redirect_uri": {MicrosoftRedirect}, "state": {"admin"}}
	return m.authority + "/" + url.PathEscape(tenant) + "/v2.0/adminconsent?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

func (m *microsoft) view(ctx context.Context) MicrosoftView {
	id := m.clientID(ctx)
	return MicrosoftView{Ready: id != "", ClientID: id, Tenant: m.tenant(ctx), Fixed: os.Getenv("ACORN_MICROSOFT_CLIENT_ID") != "", Redirect: MicrosoftRedirect}
}

func isGUID(s string) bool {
	return len(s) == 36 && strings.Count(s, "-") == 4 && strings.Trim(strings.ToLower(s), "0123456789abcdef-") == ""
}

// SetMicrosoft keeps the id of the app the user registered ("" = none), and
// the organization it is registered for ("" = every account). nil stays.
func (s *Service) SetMicrosoft(ctx context.Context, id, tenant *string) error {
	set := map[string]string{}
	if id != nil {
		v := strings.TrimSpace(*id)
		if v != "" && !isGUID(v) {
			return bad("microsoft", "Copy “Application (client) ID” from the page of your app at Microsoft.", "This is not an app ID. It looks like 1a2b3c4d-1111-2222-3333-444455556666.")
		}
		set[settingMicrosoft] = v
	}
	if tenant != nil {
		v := strings.ToLower(strings.TrimSpace(*tenant))
		if v == "common" {
			v = ""
		}
		_, notName := mailbox.EnvelopeAddress("x@" + v)
		if v != "" && !isGUID(v) && v != "organizations" && v != "consumers" && (notName != nil || !strings.Contains(v, ".") || strings.ContainsAny(v, "/:?#@")) {
			return bad("microsoft", "Copy “Directory (tenant) ID” from the page of your app at Microsoft, or leave the field empty.", "This is not a tenant ID. It looks like 1a2b3c4d-1111-2222-3333-444455556666.")
		}
		set[settingTenant] = v
	}
	for k, v := range set {
		if err := s.Store.SetSetting(ctx, k, v); err != nil {
			return err
		}
	}
	s.publish(ctx)
	return nil
}

func (m *microsoft) config(id, tenant, redirect string) *oauth2.Config {
	if tenant == "" {
		tenant = "common" // Microsoft's word for: any account
	}
	base := m.authority + "/" + url.PathEscape(tenant)
	return &oauth2.Config{ClientID: id, RedirectURL: redirect, Scopes: microsoftScopes,
		Endpoint: oauth2.Endpoint{AuthURL: base + "/oauth2/v2.0/authorize", TokenURL: base + "/oauth2/v2.0/token", AuthStyle: oauth2.AuthStyleInParams}}
}

// SignIn is where the user signs in.
type SignIn struct {
	URL   string `json:"url"`
	State string `json:"state"`
}

// StartMicrosoft begins the sign-in for an address, new or known. loopback is
// the address the app listens on.
func (s *Service) StartMicrosoft(ctx context.Context, in Input, loopback string) (SignIn, error) {
	address, err := checkAddress(trim(in.Address))
	if err != nil {
		return SignIn{}, err
	}
	id := s.ms.clientID(ctx)
	if id == "" {
		return SignIn{}, bad("microsoft", "Open Settings › Connections › Microsoft.", "%s", microsoftMissing)
	}
	if in.BotIDs != nil {
		if _, err := s.checkBots(ctx, *in.BotIDs); err != nil {
			return SignIn{}, err
		}
	}
	lb, ok := gateway.LoopbackRedirect(loopback)
	if !ok {
		return SignIn{}, bad("invalid", "Update the app.", "The app gave no address for the answer of the browser.")
	}
	u, err := url.Parse(lb)
	if err != nil {
		return SignIn{}, err
	}
	u.Host = "localhost:" + u.Port() // Microsoft ignores the port only for this name
	tenant := s.ms.tenant(ctx)
	p := &pendingSignIn{cfg: s.ms.config(id, tenant, u.String()), tenant: tenant, verifier: oauth2.GenerateVerifier(), address: address, in: in, at: s.Now()}
	state := oauth2.GenerateVerifier()
	m := s.ms
	m.mu.Lock()
	for k, v := range m.pending {
		if s.Now().Sub(v.at) > 15*time.Minute {
			delete(m.pending, k)
		}
	}
	m.pending[state] = p
	m.mu.Unlock()
	return SignIn{State: state, URL: p.cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(p.verifier), oauth2.SetAuthURLParam("login_hint", address))}, nil
}

// Answer is what the browser brought back.
type Answer struct {
	State       string `json:"state"`
	Code        string `json:"code"`
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

// FinishMicrosoft takes the answer, tries the mailbox and keeps the account.
// notice says what does not work although the account was added.
func (s *Service) FinishMicrosoft(ctx context.Context, an Answer) (a domain.MailAccount, notice string, err error) {
	m := s.ms
	m.mu.Lock()
	p := m.pending[an.State]
	delete(m.pending, an.State)
	m.mu.Unlock()
	if p == nil || an.State == "" {
		return a, "", bad("microsoft", "Start again.", "This sign-in is too old or was already used.")
	}
	if an.Error != "" {
		return a, "", microsoftRefused(p.address, an.Error, an.Description)
	}
	tok, err := p.cfg.Exchange(m.http(ctx), an.Code, oauth2.VerifierOption(p.verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode != "" {
			return a, "", microsoftRefused(p.address, re.ErrorCode, re.ErrorDescription)
		}
		return a, "", bad("microsoft", "Start again.", "Microsoft did not complete the sign-in.")
	}
	if tok.RefreshToken == "" {
		return a, "", bad("microsoft", "Start again.", "Microsoft gave no lasting sign-in.")
	}
	secret, _ := json.Marshal(microsoftToken{ClientID: p.cfg.ClientID, Tenant: p.tenant, Refresh: tok.RefreshToken, Access: tok.AccessToken, Expiry: tok.Expiry})

	f := s.Finder.Find(ctx, p.address)
	a = domain.MailAccount{ID: domain.NewID(), Address: p.address, IMAP: f.IMAP, SMTP: f.SMTP, BotIDs: []string{}, CreatedAt: s.Now()}
	if f.Provider.Auth != domain.MailAuthMicrosoft {
		ms, _ := mailbox.Guess("x@outlook.com")
		a.IMAP, a.SMTP = ms.Incoming(), domain.MailServer{Host: "smtp.office365.com", Port: 587, Security: domain.MailStartTLS}
	}
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return a, "", err
	}
	for _, old := range all {
		if strings.EqualFold(old.Address, p.address) {
			a = old
		}
	}
	a.Auth, a.User, a.Hint, a.Sending = domain.MailAuthMicrosoft, "", "", domain.MailSendingOn
	in := p.in
	if in.IMAP != nil {
		if a.IMAP, err = checkServer(*in.IMAP, "reading"); err != nil {
			return a, "", err
		}
	}
	if in.SMTP != nil {
		if a.SMTP, err = checkServer(*in.SMTP, "sending"); err != nil {
			return a, "", err
		}
	}
	// Reading and sending are two permissions of the mailbox: an organization
	// can switch off either one while the sign-in works.
	acc := mailbox.Account{Address: a.Address, Token: tok.AccessToken, Host: a.IMAP.Host, Port: a.IMAP.Port, Security: a.IMAP.Security}
	c, err := transportOf(a).Open(ctx, acc)
	switch {
	case errors.Is(err, mailbox.ErrSignIn):
		msg, hint := notOpened(a.Address)
		return a, "", bad("microsoft", hint, "%s", msg)
	case err != nil:
		return a, "", bad("servers", "Try again.", "%s", plainError(err))
	}
	c.Close()
	acc.Host, acc.Port, acc.Security = a.SMTP.Host, a.SMTP.Port, a.SMTP.Security
	switch err := transportOf(a).CheckSending(ctx, acc); {
	case domain.Deref(in.Sending) == domain.MailSendingOff:
		a.Sending = domain.MailSendingOff
	case errors.Is(err, mailbox.ErrSwitchedOff):
		a.Sending, notice = domain.MailSendingBlocked, noSending(a.Address, err)+" Searching, reading and drafts work."
	case err != nil: // it is tried again with the next connection
		a.Sending, notice = domain.MailSendingUnknown, noSending(a.Address, err)+" Searching, reading and drafts work. Acorn tries again."
	}
	in.Sending, in.IMAP, in.SMTP = nil, nil, nil
	if a, err = s.save(ctx, a, in, "", mailbox.Setup{}); err != nil {
		return a, "", err
	}
	if err := s.Store.SaveMailSecret(ctx, a.ID, secret); err != nil {
		return a, "", err
	}
	no := false
	s.told(ctx, a.ID, &no)
	s.restart(a.ID)
	s.publish(ctx)
	return a, notice, nil
}

// microsoftRefused puts an error of Microsoft's sign-in in plain words. The
// number (AADSTS…) says more than the name of the error.
func microsoftRefused(address, name, text string) error {
	has := func(codes ...string) bool {
		return slices.ContainsFunc(codes, func(c string) bool {
			_, rest, ok := strings.Cut(text, "AADSTS"+c)
			return ok && (rest == "" || rest[0] < '0' || rest[0] > '9')
		})
	}
	switch {
	case !personal(address) && (has("90094", "90095", "65001", "90008") || name == "consent_required"):
		return bad(CodeAdminApproval, "Send the approval link to your administrator. When Acorn is approved, sign in again.",
			"An administrator of your organization must approve Acorn before it can read your mail.")
	case has("65004"), name == "access_denied" && !strings.Contains(text, "AADSTS"):
		return bad("microsoft", "", "The sign-in at Microsoft was cancelled.")
	case has("50194", "50020", "700016", "90072"):
		return bad("microsoft", "Check the app ID and the tenant ID in Settings › Connections › Sign-in at Microsoft.", "The app ID belongs to another organization than %s.", address)
	case has("7000218"):
		return bad("microsoft", "At Microsoft, enter the redirect address under “Mobile and desktop applications”, not under “Web”.", "Microsoft takes Acorn for a website.")
	case has("50105", "53003", "530035"):
		return bad("microsoft", "Ask your administrator.", "Your organization blocks this sign-in: %s", firstLine(text))
	case name == "invalid_grant":
		return bad("microsoft", "Sign in again.", "Microsoft does not accept the sign-in any more.")
	}
	if text == "" {
		text = name
	}
	return bad("microsoft", "Start again.", "Microsoft refused the sign-in: %s", firstLine(text))
}

const manageApps = "Microsoft 365 admin center › Users › Active users › your name › Mail › Manage email apps"

// notOpened is about a mailbox that stays closed although the sign-in works.
func notOpened(address string) (msg, hint string) {
	msg = "Microsoft signed you in, but does not open the mailbox " + address + "."
	if personal(address) {
		return msg, "Choose this address in the browser. In Outlook.com, IMAP must also be allowed under Mail › Forwarding and IMAP."
	}
	return msg, "Choose this address in the browser. If you did, your organization has switched off IMAP for the mailbox. An administrator can switch it on: " + manageApps + " › IMAP."
}

func switchedOff(address string) string {
	if personal(address) {
		return "Microsoft has switched off sending from other programs for this account."
	}
	return "Your organization has switched off sending from other programs for this mailbox. An administrator can switch on “Authenticated SMTP” for it: " + manageApps + "."
}

func noSending(address string, err error) string {
	if errors.Is(err, mailbox.ErrSwitchedOff) {
		return switchedOff(address)
	}
	return "Sending does not work: " + plainError(err)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return domain.Truncate(strings.TrimSpace(s), 200)
}

// dropAccess makes the next token() ask for a new token: the server did not
// take the present one.
func (m *microsoft) dropAccess(ctx context.Context, account string) {
	var t microsoftToken
	b, err := m.s.Store.MailSecret(ctx, account)
	if err != nil || json.Unmarshal(b, &t) != nil || t.Access == "" {
		return
	}
	t.Access = ""
	b, _ = json.Marshal(t)
	_ = m.s.Store.SaveMailSecret(ctx, account, b)
}

func (m *microsoft) http(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, m.s.HTTP)
}

func (m *microsoft) address(ctx context.Context, account string) string {
	a, _ := m.s.Store.MailAccount(ctx, account)
	return a.Address
}

// token returns a token that is good for some minutes, and renews it when
// needed.
func (m *microsoft) token(ctx context.Context, account string, secret []byte) (string, error) {
	m.mu.Lock()
	l := m.locks[account]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[account] = l
	}
	m.mu.Unlock()
	l.Lock()
	defer l.Unlock()
	if fresh, err := m.s.Store.MailSecret(ctx, account); err == nil {
		secret = fresh // someone else may have renewed it
	}
	var t microsoftToken
	if err := json.Unmarshal(secret, &t); err != nil || t.Refresh == "" {
		return "", fmt.Errorf("%w: %w", mailbox.ErrSignIn, bad("microsoft", "Sign in again.", "There is no sign-in at Microsoft."))
	}
	if t.Access != "" && t.Expiry.Sub(m.s.Now()) > 3*time.Minute {
		return t.Access, nil
	}
	cfg := m.config(t.ClientID, t.Tenant, "")
	tok, err := cfg.TokenSource(m.http(ctx), &oauth2.Token{RefreshToken: t.Refresh}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && slices.Contains([]string{"invalid_grant", "interaction_required", "consent_required", "invalid_client", "unauthorized_client"}, re.ErrorCode) {
			return "", fmt.Errorf("%w: %w", mailbox.ErrSignIn, microsoftRefused(m.address(ctx, account), re.ErrorCode, re.ErrorDescription))
		}
		return "", fmt.Errorf("%w: Microsoft's sign-in server does not answer", mailbox.ErrUnreachable)
	}
	t.Access, t.Expiry = tok.AccessToken, tok.Expiry
	if tok.RefreshToken != "" {
		t.Refresh = tok.RefreshToken // Microsoft hands out a new one each time
	}
	b, _ := json.Marshal(t)
	// Kept also when the caller has gone: the old key may be used up.
	if err := m.s.Store.SaveMailSecret(context.WithoutCancel(ctx), account, b); err != nil {
		return "", err
	}
	return t.Access, nil
}
