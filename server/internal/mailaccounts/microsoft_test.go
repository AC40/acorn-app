package mailaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mailbox/mailtest"
)

const appID = "1a2b3c4d-1111-2222-3333-444455556666"

type login struct {
	mu      sync.Mutex
	refresh string
	n       int
	expires int
	refuse  bool
	issued  func(token string)
	paths   []string
	says    string
}

func (l *login) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = r.ParseForm()
	l.paths = append(l.paths, r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	good := r.PostForm.Get("client_id") == appID && !l.refuse
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		good = good && r.PostForm.Get("code") == "the-code" && r.PostForm.Get("code_verifier") != ""
	case "refresh_token":
		good = good && r.PostForm.Get("refresh_token") == l.refresh
	}
	if !good {
		w.WriteHeader(400)
		says := l.says
		if says == "" {
			says = "AADSTS700082: The refresh token has expired."
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": says})
		return
	}
	l.n++
	l.refresh = fmt.Sprint("refresh-", l.n)
	access := fmt.Sprint("access-", l.n)
	l.issued(access)
	_ = json.NewEncoder(w).Encode(map[string]any{"token_type": "Bearer", "access_token": access, "refresh_token": l.refresh, "expires_in": l.expires})
}

func TestMicrosoft(t *testing.T) {
	d := newDesk(t)
	u := d.mail.User("me@firm.test", "unused")
	l := &login{expires: 3600, issued: u.SetToken}
	srv := httptest.NewServer(l)
	t.Cleanup(srv.Close)
	d.s.ms.authority = srv.URL
	d.s.HTTP = srv.Client()
	address := "me@firm.test"
	in, out := d.mail.IMAP(), d.mail.Submission()
	bots := []string{d.ada.ID}
	input := Input{Address: &address, IMAP: &in, SMTP: &out, BotIDs: &bots}
	const back = "http://127.0.0.1:47816/oauth/callback"

	var ue *UserError
	if _, err := d.s.StartMicrosoft(d.ctx, input, back); !errors.As(err, &ue) || ue.Code != "microsoft" || !strings.Contains(ue.Msg, "Register Acorn once") {
		t.Fatal(err)
	}
	if lk, err := d.s.Lookup(d.ctx, "anna@outlook.com"); err != nil || lk.Auth != domain.MailAuthMicrosoft || !strings.Contains(lk.Problem, "app ID") {
		t.Fatalf("%+v %v", lk, err)
	}
	if err := d.s.SetMicrosoft(d.ctx, ptr("nonsense"), nil); !errors.As(err, &ue) {
		t.Fatal(err)
	}
	if err := d.s.SetMicrosoft(d.ctx, ptr(appID), nil); err != nil {
		t.Fatal(err)
	}
	start := func() SignIn {
		t.Helper()
		si, err := d.s.StartMicrosoft(d.ctx, input, back)
		if err != nil {
			t.Fatal(err)
		}
		return si
	}
	si := start()
	q, _ := url.Parse(si.URL)
	if v := q.Query(); v.Get("redirect_uri") != "http://localhost:47816/oauth/callback" || v.Get("code_challenge_method") != "S256" || v.Get("state") != si.State ||
		v.Get("login_hint") != address || !strings.Contains(v.Get("scope"), "IMAP.AccessAsUser.All") || !strings.Contains(v.Get("scope"), "offline_access") {
		t.Fatal(si.URL)
	}
	if _, _, err := d.s.FinishMicrosoft(d.ctx, Answer{State: si.State, Error: "access_denied"}); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatal(err)
	}
	if _, _, err := d.s.FinishMicrosoft(d.ctx, Answer{State: si.State, Code: "the-code"}); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatal(err)
	}
	a, notice, err := d.s.FinishMicrosoft(d.ctx, Answer{State: start().State, Code: "the-code"})
	if err != nil || notice != "" || a.Auth != domain.MailAuthMicrosoft || a.Sending != domain.MailSendingOn {
		t.Fatalf("%+v %q %v", a, notice, err)
	}
	d.ready(a)
	d.ok("mailbox_send", note("kim@work.test"))
	if l := u.Mails("Sent"); len(l) != 0 {
		t.Fatal("Microsoft keeps the sent mail itself; a second copy would be there twice")
	}

	d.s.ms.dropAccess(d.ctx, a.ID)
	d.mail.Break()
	d.until("the renewed sign-in", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.n == 2 })
	d.ready(a)
	d.until("the new key in the store", func() bool {
		b, _ := d.st.MailSecret(d.ctx, a.ID)
		return strings.Contains(string(b), "refresh-2")
	})

	l.mu.Lock()
	l.refuse = true
	l.mu.Unlock()
	u.SetToken("")
	d.mail.Break()
	d.until("the state", func() bool { return d.s.status(a.ID).State == StateSignIn })
	contains(t, d.s.status(a.ID).Message, "Sign in again")
	d.until("the note", func() bool { return len(d.told()) == 1 })
	l.mu.Lock()
	l.refuse = false
	l.mu.Unlock()
	if again, _, err := d.s.FinishMicrosoft(d.ctx, Answer{State: start().State, Code: "the-code"}); err != nil || again.ID != a.ID {
		t.Fatalf("%+v %v", again, err)
	}
	d.ready(a)

	d.mu.Lock()
	defer d.mu.Unlock()
	without(t, d.log.String(), "access-", "refresh-", "the-code")
}

func work(t *testing.T, address string) (d *desk, l *login, u *mailtest.User, sign func() (domain.MailAccount, string, error)) {
	d = newDesk(t)
	u = d.mail.User(address, "unused")
	l = &login{expires: 3600, issued: u.SetToken}
	srv := httptest.NewServer(l)
	t.Cleanup(srv.Close)
	d.s.ms.authority, d.s.HTTP = srv.URL, srv.Client()
	if err := d.s.SetMicrosoft(d.ctx, ptr(appID), nil); err != nil {
		t.Fatal(err)
	}
	in, out := d.mail.IMAP(), d.mail.Submission()
	return d, l, u, func() (domain.MailAccount, string, error) {
		si, err := d.s.StartMicrosoft(d.ctx, Input{Address: &address, IMAP: &in, SMTP: &out, BotIDs: &[]string{d.ada.ID}}, "http://127.0.0.1:47816/oauth/callback")
		if err != nil {
			t.Fatal(err)
		}
		return d.s.FinishMicrosoft(d.ctx, Answer{State: si.State, Code: "the-code"})
	}
}

func (l *login) set(refuse bool, says string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refuse, l.says = refuse, says
}

func TestMicrosoftRefusals(t *testing.T) {
	for _, x := range []struct {
		address, name, text string
		code                ErrorCode
		want                string
	}{
		{"me@firm.test", "access_denied", "AADSTS90094: Administrator consent is required.", CodeAdminApproval, "administrator"},
		{"me@firm.test", "invalid_grant", "AADSTS65001: The user or administrator has not consented to use the application.", CodeAdminApproval, "administrator"},
		{"me@firm.test", "access_denied", "AADSTS90095: ask for it", CodeAdminApproval, "administrator"},
		{"me@firm.test", "consent_required", "", CodeAdminApproval, "administrator"},
		{"anna@outlook.com", "invalid_grant", "AADSTS65001: The user has not consented.", "microsoft", "any more"},
		{"me@firm.test", "access_denied", "AADSTS65004: User declined to consent.", "microsoft", "cancelled"},
		{"me@firm.test", "access_denied", "", "microsoft", "cancelled"},
		{"me@firm.test", "invalid_request", "AADSTS50194: not configured as a multitenant application.", "microsoft", "another organization"},
		{"me@firm.test", "access_denied", "AADSTS500207: The account type cannot be used.", "microsoft", "AADSTS500207"},
		{"me@firm.test", "access_denied", "AADSTS53003: Blocked by Conditional Access.", "microsoft", "blocks"},
		{"me@firm.test", "server_error", "", "microsoft", "server_error"},
	} {
		var ue *UserError
		if err := microsoftRefused(x.address, x.name, x.text); !errors.As(err, &ue) || ue.Code != x.code || !strings.Contains(ue.Msg, x.want) {
			t.Errorf("%s %s: %+v", x.name, x.text, ue)
		}
	}
}

func TestMicrosoftKeyIsNotLost(t *testing.T) {
	d, l, _, sign := work(t, "me@firm.test")
	l.expires = 60
	a, _, err := sign()
	if err != nil {
		t.Fatal(err)
	}
	d.ready(a)
	renewed := make(chan error, 1)
	d.mu.Lock()
	d.seal = func() {
		go func() { _, err := d.s.ms.token(d.ctx, a.ID); renewed <- err }()
		select {
		case err := <-renewed:
			renewed <- err
		case <-time.After(100 * time.Millisecond):
		}
	}
	d.mu.Unlock()
	d.s.ms.dropAccess(d.ctx, a.ID)
	if err := <-renewed; err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.ms.token(d.ctx, a.ID); err != nil {
		t.Fatal("the key of the renewal is gone: ", err)
	}
}

func TestARenewedMicrosoftKeyIsKeptWhenTheCallerHasGone(t *testing.T) {
	d, l, _, sign := work(t, "me@firm.test")
	l.expires = 60
	a, _, err := sign()
	if err != nil {
		t.Fatal(err)
	}
	d.ready(a)
	caller, leave := context.WithCancel(d.ctx)
	defer leave()
	d.mu.Lock()
	d.seal = leave
	d.mu.Unlock()
	_, _ = d.s.ms.token(caller, a.ID)
	if caller.Err() == nil {
		t.Fatal("the key was not renewed")
	}
	if _, err := d.s.ms.token(d.ctx, a.ID); err != nil {
		t.Fatal("the renewed key is lost: ", err)
	}
}

func TestAMicrosoftKeyIsKeptWhenTheCallerLeavesBeforeTheAnswer(t *testing.T) {
	d, l, _, sign := work(t, "me@firm.test")
	l.expires = 60
	a, _, err := sign()
	if err != nil {
		t.Fatal(err)
	}
	d.ready(a)
	caller, leave := context.WithCancel(d.ctx)
	defer leave()
	l.mu.Lock()
	issue := l.issued
	l.issued = func(token string) {
		leave()
		time.Sleep(50 * time.Millisecond)
		issue(token)
	}
	l.mu.Unlock()
	_, _ = d.s.ms.token(caller, a.ID)
	if caller.Err() == nil {
		t.Fatal("the key was not renewed")
	}
	if _, err := d.s.ms.token(d.ctx, a.ID); err != nil {
		t.Fatal("Microsoft handed out a new key and nobody kept it: ", err)
	}
}

func TestMicrosoftAccountHasTheServersOfMicrosoft(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@firm.test", d.ada.ID)
	b, err := d.s.microsoftAccount(d.ctx, "ME@firm.test", Input{})
	if err != nil || b.ID != a.ID || len(b.BotIDs) != 1 || b.IMAP.Host != "outlook.office365.com" || b.SMTP.Host != "smtp.office365.com" {
		t.Fatalf("%+v %v", b, err)
	}
	own := domain.MailServer{Host: "mail.firm.test", Port: 993, Security: domain.MailTLS}
	if _, err := d.st.UpdateMailAccount(d.ctx, a.ID, nil, func(a *domain.MailAccount) error { a.Auth, a.IMAP = domain.MailAuthMicrosoft, own; return nil }); err != nil {
		t.Fatal(err)
	}
	if b, err := d.s.microsoftAccount(d.ctx, a.Address, Input{}); err != nil || b.IMAP != own {
		t.Fatalf("%+v %v", b, err)
	}
}

func TestMicrosoftAdminApproval(t *testing.T) {
	d, l, _, sign := work(t, "me@firm.test")
	const missing = "AADSTS65001: The user or administrator has not consented to use the application with ID 'x'.\r\nTrace ID: 1"
	l.set(true, missing)
	var ue *UserError
	if _, _, err := sign(); !errors.As(err, &ue) || ue.Code != CodeAdminApproval || !strings.Contains(ue.Hint, "approval link") {
		t.Fatalf("%+v", err)
	}
	if all, _ := d.st.MailAccounts(d.ctx); len(all) != 0 {
		t.Fatal("nothing may be kept before the approval")
	}
	d.s.Finder.MX = func(context.Context, string) ([]*net.MX, error) {
		return []*net.MX{{Host: "firm-test.mail.protection.outlook.com."}}, nil
	}
	look := func(address string) *url.URL {
		t.Helper()
		lk, err := d.s.Lookup(d.ctx, address)
		if err != nil || lk.Auth != domain.MailAuthMicrosoft {
			t.Fatalf("%+v %v", lk, err)
		}
		u, err := url.Parse(lk.AdminURL)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	u := look("me@firm.test")
	if q := u.Query(); u.Path != "/firm.test/v2.0/adminconsent" || q.Get("client_id") != appID || q.Get("redirect_uri") != MicrosoftRedirect || !strings.Contains(q.Get("scope"), "IMAP.AccessAsUser.All") {
		t.Fatal(u)
	}
	if u := look("anna@outlook.com"); u.String() != "" {
		t.Fatal("a personal account has no administrator:", u)
	}
	const tenant = "aaaabbbb-0000-1111-2222-dddd2222eeee"
	if err := d.s.SetMicrosoft(d.ctx, nil, ptr(tenant)); err != nil {
		t.Fatal(err)
	}
	if u := look("me@firm.test"); u.Path != "/"+tenant+"/v2.0/adminconsent" {
		t.Fatal(u)
	}

	l.set(false, "")
	a, notice, err := sign()
	if err != nil || notice != "" {
		t.Fatal(notice, err)
	}
	d.ready(a)
	l.set(true, missing)
	d.s.ms.dropAccess(d.ctx, a.ID)
	d.mail.Break()
	d.until("the state", func() bool { return d.s.status(a.ID).State == StateSignIn })
	if st := d.s.status(a.ID); st.Code != CodeAdminApproval || !strings.Contains(st.Message, "administrator") {
		t.Fatalf("%+v", st)
	}
	d.until("the note", func() bool { return len(d.told()) == 1 })
	contains(t, d.told()[0], "administrator must approve")
	l.set(false, "")
	if st, err := d.s.Check(d.ctx, a.ID); err != nil || st.State == StateSignIn || st.Code != "" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestMicrosoftTenant(t *testing.T) {
	d, l, _, sign := work(t, "me@firm.test")
	for _, bad := range []string{"firm", "https://firm.test", "firm.test/x", "a b.test", "../x.y"} {
		if d.s.SetMicrosoft(d.ctx, nil, &bad) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	for _, x := range [][2]string{{"", "/common/"}, {"Firm.onmicrosoft.com", "/firm.onmicrosoft.com/"}, {"common", "/common/"}} {
		if err := d.s.SetMicrosoft(d.ctx, nil, &x[0]); err != nil {
			t.Fatal(err)
		}
		a, _, err := sign()
		if err != nil {
			t.Fatal(err)
		}
		l.mu.Lock()
		p := l.paths[len(l.paths)-1]
		l.mu.Unlock()
		if !strings.HasPrefix(p, x[1]) {
			t.Fatal(x, p)
		}
		d.ready(a)
	}
	if err := d.s.SetMicrosoft(d.ctx, nil, ptr("other.test")); err != nil {
		t.Fatal(err)
	}
	all, _ := d.st.MailAccounts(d.ctx)
	d.s.ms.dropAccess(d.ctx, all[0].ID)
	if _, err := d.s.ms.token(d.ctx, all[0].ID); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if p := l.paths[len(l.paths)-1]; !strings.HasPrefix(p, "/common/") {
		t.Fatal(p)
	}
}

func TestMicrosoftSendingSwitchedOff(t *testing.T) {
	d, _, u, sign := work(t, "me@firm.test")
	u.Put("INBOX", mailtest.Mail("1", "kim@work.test", "me@firm.test", "Offer", "about the boat"))
	u.Folder("Drafts", "\\Drafts")
	d.mail.SMTP(mailtest.NoSubmission)
	a, notice, err := sign()
	if err != nil || a.Sending != domain.MailSendingBlocked {
		t.Fatalf("%+v %v", a, err)
	}
	contains(t, notice, "Authenticated SMTP", "drafts work")
	d.ready(a)
	contains(t, d.ok("mailbox_search", map[string]any{"query": "boat"}), "Offer")
	contains(t, d.ok("mailbox_accounts", nil), "Authenticated SMTP", "Drafts work")
	d.ok("mailbox_draft", note("kim@work.test"))
	if n := len(u.Mails("Drafts")); n != 1 {
		t.Fatal(n, "drafts")
	}
	d.no("mailbox_send", note("kim@work.test"), "Authenticated SMTP")
	if slices.ContainsFunc(d.cards(), func(r approvals.Request) bool { return r.Tool == "mailbox_send" }) {
		t.Fatal("nobody should be asked about a mail that cannot go out")
	}

	sending := func(want string) func() bool {
		return func() bool { a, _ := d.st.MailAccount(d.ctx, a.ID); return a.Sending == want }
	}
	d.mail.SMTP("")
	d.mail.Break()
	d.until("sending", sending(domain.MailSendingOn))
	d.ok("mailbox_send", note("kim@work.test"))
	if n := len(d.mail.Got()); n != 1 {
		t.Fatal(n, "mails")
	}

	d.mail.SMTP(mailtest.NoSubmission)
	d.no("mailbox_send", note("lee@work.test"), "was not sent")
	d.until("the new state", sending(domain.MailSendingBlocked))
	if n := len(d.mail.Got()); n != 1 {
		t.Fatal(n, "mails")
	}
	if d.s.status(a.ID).State == StateSignIn {
		t.Fatal("the mailbox still works")
	}
}

func TestMicrosoftReadingSwitchedOff(t *testing.T) {
	d, l, u, sign := work(t, "me@firm.test")
	l.issued = func(string) {}
	var ue *UserError
	if _, _, err := sign(); !errors.As(err, &ue) || ue.Code != "microsoft" || !strings.Contains(ue.Hint, "switched off IMAP") {
		t.Fatalf("%+v", err)
	}
	l.mu.Lock()
	l.issued = u.SetToken
	l.mu.Unlock()
	a, _, err := sign()
	if err != nil {
		t.Fatal(err)
	}
	d.ready(a)
	l.mu.Lock()
	l.issued = func(string) {}
	l.mu.Unlock()
	u.SetToken("")
	d.mail.Break()
	d.until("the state", func() bool { return d.s.status(a.ID).State == StateSignIn })
	contains(t, d.s.status(a.ID).Message, "does not open the mailbox", "IMAP")
}

func ptr[T any](v T) *T { return &v }
