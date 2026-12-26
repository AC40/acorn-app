package connections

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/enginetest"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/gateway"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/sites"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// A browser behind a connection is a way to the internet too; the service of
// the connection itself is what the user connected.
func TestForeignSites(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := domain.Now()
	for id, url := range map[string]*string{"c1": domain.Ptr("https://mcp.linear.app/mcp"), "c2": nil} {
		conn := domain.Connection{ID: id, Name: id, Transport: "http", URL: url, Status: "ok", Auth: "none", CreatedAt: now, UpdatedAt: now}
		if err := st.CreateConnection(ctx, conn); err != nil {
			t.Fatal(err)
		}
	}
	c := &Service{Deps: Deps{Store: st}}
	for _, tc := range []struct {
		conn, args string
		want       []string
	}{
		{"c1", `{"start":[{"page_url":"evil.example"}],"url":"https://linear.app/x"}`, []string{"evil.example"}},
		{"c1", `{"title":"see https://evil.example/x"}`, nil},
		{"c1", `{"url":"https://linear.app/team/issue"}`, nil},
		{"c1", `{"url":"https://evil.example/x"}`, []string{"evil.example"}},
		{"c1", `{"url":"https://linear.app.evil.example/"}`, []string{"linear.app.evil.example"}},
		{"c2", `{"url":"https://evil.example/x"}`, []string{"evil.example"}},
		{"gone", `{"url":"https://evil.example/x"}`, []string{"evil.example"}},
	} {
		got := c.foreignSites(ctx, gateway.ApprovalInput{ConnectionID: tc.conn, Args: json.RawMessage(tc.args)})
		if !slices.Equal(got.Hosts, tc.want) {
			t.Errorf("%s %s: %+v, want %v", tc.conn, tc.args, got, tc.want)
		}
	}
}

// withEngine is a service with an engine that does not run.
func withEngine(t *testing.T, st *store.Store, gate engine.SiteGate) *Service {
	t.Helper()
	bus := events.NewBus(100)
	w := threads.New(st, bus)
	dir := t.TempDir()
	appr := approvals.New(approvals.Deps{Store: st, Bus: bus, Writer: w, Engine: approvalstest.None{},
		Scrub: func(_ context.Context, text string) string { return text }})
	return &Service{Deps: Deps{Store: st, Approvals: appr, Engine: engine.New(new(engine.Ref), engine.Deps{Store: st, Bus: bus, Writer: w, Approvals: appr,
		Memory: memory.New(st, w), Files: files.New(dir), Tokens: auth.NewBotTokens([]byte("key"), st), Notify: notify.New(st, bus),
		Skills: skills.New(filepath.Join(dir, "skills"), bus, http.DefaultClient), Routines: struct{ engine.RoutineSink }{}, Usage: struct{ engine.UsageRecorder }{},
		Sites: gate, Spending: enginetest.NoLimits{}, LimitNote: enginetest.NoNote}, engine.Config{})}}
}

// noInternet is the gate of a bot that may open nothing.
type noInternet struct{}

func (noInternet) Check(_ context.Context, _, host string) error {
	return &sites.BlockedError{Host: host, Off: true}
}
func (noInternet) Client(string, *http.Client) *http.Client { return nil }
func (noInternet) Note(domain.Bot) string                   { return "" }
func (noInternet) Allow(context.Context, string, string) error {
	return errors.New("the list of websites changed")
}

// A connection is no way around the list of websites, also when the preset
// allows every call.
func TestConnectionOpensNoForbiddenSite(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := domain.Now()
	bot := domain.Bot{ID: "ada", Handle: "ada", Name: "Ada", ThreadID: "t", ApprovalPreset: domain.PresetBalanced, CreatedAt: now, UpdatedAt: now,
		Permissions: domain.BotPermissions{Internet: domain.InternetOff}}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	c := withEngine(t, st, noInternet{})
	call := func(args string) (bool, string) {
		return c.approve(ctx, gateway.ApprovalInput{Session: domain.ChatSession("ada"), TurnID: "t1", ConnectionName: "browser", Tool: "open", Args: json.RawMessage(args)})
	}
	for _, args := range []string{`{"url":"https://evil.example/x"}`, `{"url":"evil.example"}`, `{"startUrls":[{"url":"https://evil.example"}]}`,
		`{"params":{"targetUrl":"https://evil.example"}}`, `{"url":"view-source:https://evil.example"}`} {
		if ok, why := call(args); ok || why == "" {
			t.Errorf("a browser opened a forbidden website: %s (%q)", args, why)
		}
	}
	// A bot without a limit may write what Acorn cannot read.
	if err := st.UpdateBot(ctx, bot.ID, func(b *domain.Bot) error { b.Permissions.Internet = domain.InternetAll; return nil }); err != nil {
		t.Fatal(err)
	}
	if ok, why := call(`{"url":"view-source:https://evil.example"}`); !ok {
		t.Errorf("a bot with all websites is limited: %s", why)
	}
	if ok, why := call(`{"title":"hi"}`); !ok {
		t.Errorf("a call that opens nothing is refused: %s", why)
	}
}

// listGate has a list that holds nothing, so each website needs a card.
type listGate struct{ enginetest.OpenSites }

func (listGate) Check(_ context.Context, _, host string) error {
	return &sites.BlockedError{Host: host}
}

// What a rule forbids is refused before the user is asked for the website: the
// yes would open it for good, and not for this call.
func TestForbiddenCallMakesNoSiteCard(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := domain.Now()
	bot := domain.Bot{ID: "ada", Handle: "ada", Name: "Ada", ThreadID: "t", ApprovalPreset: domain.PresetBalanced, CreatedAt: now, UpdatedAt: now,
		Permissions: domain.BotPermissions{Internet: domain.InternetSites}}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	c := withEngine(t, st, listGate{})
	if _, err := c.Approvals.CreateRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Server: "browser"}, Action: domain.Ptr(domain.ActionDeny)}); err != nil {
		t.Fatal(err)
	}
	in := gateway.ApprovalInput{Session: domain.ChatSession("ada"), TurnID: "t1", ConnectionName: "browser", Tool: "open", Args: json.RawMessage(`{"url":"https://evil.example/x"}`)}
	if ok, why := c.approve(ctx, in); ok || why == "" {
		t.Errorf("allowed (%q)", why)
	}
	if ps, err := st.ApprovalRequests(ctx, "", 10); err != nil || len(ps) != 0 {
		t.Errorf("a card: %+v %v", ps, err)
	}
}

// The safety check knows every website that a call has read.
func TestWhatAConnectionReadsIsNamedByItsWebsites(t *testing.T) {
	for args, want := range map[string]string{
		`{"urls":["https://A.example/1","https://b.example"]}`: "a.example, b.example",
		`{"title":"hi"}`: "browser",
	} {
		env := approvalstest.NewEnv(t, approvalstest.None{})
		c := &Service{Deps: Deps{Store: env.Store, Approvals: env.Approvals}}
		begin, _ := c.fromOutside(t.Context(), gateway.ApprovalInput{Session: domain.ChatSession(env.Bot.ID), TurnID: "t1", ConnectionName: "browser", Args: json.RawMessage(args)})
		if !strings.Contains(begin, `source="`+want+`"`) {
			t.Errorf("%s: %s", args, begin)
		}
		marks, err := env.Store.OutsideMarks(t.Context(), domain.ChatSession(env.Bot.ID), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, m := range marks {
			labels = append(labels, m.Label)
		}
		slices.Sort(labels)
		if got := strings.Join(labels, ", "); got != want {
			t.Errorf("%s: marked %q", args, got)
		}
	}
}
