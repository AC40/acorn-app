package mailaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/mailbox"
	"acorn/internal/mailbox/mailtest"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// desk is a user with a mail server on this machine, two bots and somebody
// who answers the approval cards.
type desk struct {
	t    *testing.T
	ctx  context.Context
	dir  string
	st   *store.Store
	s    *Service
	mail *mailtest.Server
	ada  domain.Bot // has the accounts
	bob  domain.Bot // has none

	mu     sync.Mutex
	asked  []approvals.Request
	answer func(approvals.Request) approvals.Decision
	notes  []string
	reads  []string // who reads along
	log    bytes.Buffer
}

func (d *desk) Check(_ context.Context, r approvals.Request) approvals.Decision {
	if r.ReadOnly != nil && *r.ReadOnly {
		return approvals.Decision{Allowed: true}
	}
	d.mu.Lock()
	d.asked = append(d.asked, r)
	f := d.answer
	d.mu.Unlock()
	if f == nil {
		return approvals.Decision{Allowed: true}
	}
	return f(r)
}

func (d *desk) Notify(_ context.Context, _, title, body string, _ *string) (domain.Notification, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notes = append(d.notes, title+": "+body)
	return domain.Notification{}, nil
}

func (d *desk) told() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.notes...)
}

func (d *desk) cards() []approvals.Request {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]approvals.Request(nil), d.asked...)
}

func (d *desk) Readers(_ context.Context, call tools.Call) ([]string, error) {
	return append([]string{call.BotID}, d.reads...), nil
}

type locked struct{ d *desk }

func (l locked) Write(b []byte) (int, error) {
	l.d.mu.Lock()
	defer l.d.mu.Unlock()
	return l.d.log.Write(b)
}

var quick = timing{retry: []time.Duration{20 * time.Millisecond}, signIn: []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}, slow: time.Hour,
	folders: time.Hour, flags: 0, batch: 5, sent: []time.Duration{10 * time.Millisecond}}

func newDesk(t *testing.T) *desk {
	t.Helper()
	t.Parallel()
	d := &desk{t: t, ctx: t.Context(), dir: t.TempDir(), mail: mailtest.New(t)}
	var err error
	if d.st, err = store.Open(d.ctx, filepath.Join(d.dir, "a.db"), store.NewDevSealer()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.st.Close() })
	for _, x := range []struct {
		b    *domain.Bot
		name string
	}{{&d.ada, "Ada"}, {&d.bob, "Bob"}} {
		now := domain.Now()
		*x.b = domain.Bot{ID: domain.NewID(), Handle: strings.ToLower(x.name), Name: x.name, ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
		if err := d.st.CreateBot(d.ctx, *x.b); err != nil {
			t.Fatal(err)
		}
	}
	d.open()
	t.Cleanup(func() { d.s.Close() })
	return d
}

// open starts the service; again after a stop of the server.
func (d *desk) open() {
	d.t.Helper()
	s, err := New(d.ctx, d.st, d.dir, slog.New(slog.NewTextHandler(locked{d}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		d.t.Fatal(err)
	}
	s.timing, s.Notify, s.Approvals, s.Readers, s.Files = quick, d, d, d, files.New(d.dir)
	s.Finder = nowhere() // never the internet
	d.s = s
	if err := s.Start(d.ctx); err != nil {
		d.t.Fatal(err)
	}
}

type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

func nowhere() *mailbox.Finder {
	return &mailbox.Finder{HTTP: &http.Client{Transport: offline{}},
		MX: func(context.Context, string) ([]*net.MX, error) { return nil, errors.New("offline") },
		SRV: func(context.Context, string, string, string) (string, []*net.SRV, error) {
			return "", nil, errors.New("offline")
		},
		Probe: func(context.Context, domain.MailServer) bool { return false }}
}

// add makes a mailbox on the server and an account for it.
func (d *desk) add(address string, bots ...string) (*mailtest.User, domain.MailAccount) {
	d.t.Helper()
	u := d.mail.User(address, "pw")
	return u, d.connect(address, bots...)
}

func (d *desk) input(address, pw string, bots ...string) Input {
	in, out := d.mail.IMAP(), d.mail.Submission()
	if bots == nil {
		bots = []string{}
	}
	return Input{Address: &address, Password: &pw, IMAP: &in, SMTP: &out, BotIDs: &bots}
}

func (d *desk) connect(address string, bots ...string) domain.MailAccount {
	d.t.Helper()
	a, err := d.s.Add(d.ctx, d.input(address, "pw", bots...))
	if err != nil {
		d.t.Fatal(err)
	}
	return a
}

func (d *desk) until(what string, f func() bool) {
	d.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	d.t.Fatalf("waited too long for: %s", what)
}

// ready waits for the first copy of an account.
func (d *desk) ready(a domain.MailAccount) {
	d.t.Helper()
	d.until("the copy of "+a.Address, func() bool {
		return d.s.copy.state(d.ctx, a.ID).Complete && d.s.status(a.ID).State == StateOK
	})
}

func (d *desk) mails(a domain.MailAccount) int { return d.s.copy.state(d.ctx, a.ID).Mails }

func (d *desk) callAs(b domain.Bot, name string, args map[string]any) tools.Result {
	d.t.Helper()
	ts, err := d.s.ToolsFor(d.ctx, d.ada.ID)
	if err != nil {
		d.t.Fatal(err)
	}
	for _, x := range ts {
		if x.Name == name {
			raw, _ := json.Marshal(args)
			r, err := x.Handler(d.ctx, tools.Call{BotID: b.ID, TurnID: "turn", Args: raw})
			if err != nil {
				d.t.Fatal(err)
			}
			return r
		}
	}
	d.t.Fatalf("no tool %s", name)
	return tools.Result{}
}

func text(r tools.Result) string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

// ok calls a tool that must work, no one that must not.
func (d *desk) ok(name string, args map[string]any) string {
	d.t.Helper()
	r := d.callAs(d.ada, name, args)
	if r.IsError {
		d.t.Fatalf("%s %v: %s", name, args, text(r))
	}
	return text(r)
}

func (d *desk) no(name string, args map[string]any, want string) string {
	d.t.Helper()
	r := d.callAs(d.ada, name, args)
	if !r.IsError || !strings.Contains(text(r), want) {
		d.t.Fatalf("%s %v: error %v, want %q in: %s", name, args, r.IsError, want, text(r))
	}
	return text(r)
}

// id finds the id of the mail with a subject.
func (d *desk) id(subject string) string {
	d.t.Helper()
	var ids []string
	l, err := d.s.copy.query(d.ctx, `SELECT `+mailCols+` FROM mails m WHERE m.subject = ?`, subject)
	if err != nil {
		d.t.Fatal(err)
	}
	for _, m := range l {
		ids = append(ids, m.ID)
	}
	if len(ids) != 1 {
		d.t.Fatalf("%d mails with the subject %q", len(ids), subject)
	}
	return ids[0]
}

func contains(t *testing.T, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Fatalf("%q is missing in:\n%s", w, s)
		}
	}
}

func without(t *testing.T, s string, no ...string) {
	t.Helper()
	for _, w := range no {
		if strings.Contains(s, w) {
			t.Fatalf("%q must not be in:\n%s", w, s)
		}
	}
}
