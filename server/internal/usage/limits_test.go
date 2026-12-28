package usage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fakeToken = "test-token-not-real"

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeReader(t *testing.T) {
	home := t.TempDir()
	exp := time.Now().Add(time.Hour).UnixMilli()
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"),
		fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d,"subscriptionType":"max","rateLimitTier":"default_claude_max_20x"}}`, fakeToken, exp))
	var auth, beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, beta = r.Header.Get("Authorization"), r.Header.Get("anthropic-beta")
		fmt.Fprint(w, `{"five_hour":{"utilization":42,"resets_at":"2026-12-18T16:30:00+00:00"},
			"seven_day":{"utilization":18.5,"resets_at":"2026-12-22T08:00:00Z"},
			"seven_day_opus":{"utilization":3,"resets_at":null},
			"seven_day_sonnet":null,
			"model_scoped":[{"display_name":"Fable","utilization":7,"resets_at":"2026-12-22T08:00:00Z"}],
			"limits":[{"kind":"weekly_all","percent":18},{"kind":"weekly_scoped","percent":7,"percent_precise":6.5,"scope":{"model":{"display_name":"Fable"}}},
				{"kind":"weekly_scoped","percent":30,"scope":{"model":{"display_name":"Nova Lite"}}}],
			"extra_usage":{"is_enabled":true,"monthly_limit":5000,"used_credits":1250,"utilization":null}}`)
	}))
	defer srv.Close()
	r := &ClaudeReader{Home: home, URL: srv.URL}
	l, err := r.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer "+fakeToken || beta != "oauth-2025-04-20" {
		t.Fatalf("headers: auth ok=%v beta=%q", auth == "Bearer "+fakeToken, beta)
	}
	if l.Plan == nil || *l.Plan != "Max 20×" {
		t.Fatalf("plan = %v", l.Plan)
	}
	ids := []string{}
	for _, w := range l.Windows {
		ids = append(ids, w.ID)
	}
	if strings.Join(ids, ",") != "five_hour,seven_day,seven_day_opus,model_fable,model_nova_lite,extra_usage" {
		t.Fatalf("windows = %v", ids)
	}
	w := l.Windows[0]
	if w.Label != "Session" || w.UsedPercent != 42 || w.ResetsAt == nil || w.ResetsAt.Hour() != 16 || w.Kind != "session" {
		t.Fatalf("session window = %+v", w)
	}
	if l.Windows[2].ResetsAt != nil || l.Windows[1].Label != "Week" {
		t.Fatalf("week windows = %+v", l.Windows[1:3])
	}
	if l.Windows[5].UsedPercent != 25 || l.Windows[3].UsedPercent != 7 || l.Windows[4].Label != "Nova Lite week" {
		t.Fatalf("model and extra windows = %+v", l.Windows[3:])
	}

	srvIdle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"five_hour":null,"seven_day":{"utilization":42.0,"utilization_precise":41.7,"resets_at":"2026-12-24T23:00:00+00:00"}}`)
	}))
	defer srvIdle.Close()
	l, err = (&ClaudeReader{Home: home, URL: srvIdle.URL}).Read(context.Background())
	if err != nil || len(l.Windows) != 2 || l.Windows[0].UsedPercent != 0 || l.Windows[0].ResetsAt != nil || l.Windows[1].UsedPercent != 41.7 {
		t.Fatalf("idle = %+v %v", l.Windows, err)
	}

	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer srv401.Close()
	_, err = (&ClaudeReader{Home: home, URL: srv401.URL}).Read(context.Background())
	var re *ReadError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "did not accept") {
		t.Fatalf("401 err = %v", err)
	}
	if strings.Contains(err.Error(), fakeToken) {
		t.Fatal("error carries the token")
	}

	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"),
		fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, fakeToken, time.Now().Add(-time.Minute).UnixMilli()))
	hits := 0
	srvCount := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srvCount.Close()
	_, err = (&ClaudeReader{Home: home, URL: srvCount.URL}).Read(context.Background())
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "renewing") || hits != 0 {
		t.Fatalf("expired: err=%v hits=%d", err, hits)
	}

	_, err = (&ClaudeReader{Home: t.TempDir(), URL: srv.URL}).Read(context.Background())
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "not signed in") {
		t.Fatalf("no creds err = %v", err)
	}
}

func TestCodexReaderHTTP(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "auth.json"),
		fmt.Sprintf(`{"OPENAI_API_KEY":null,"tokens":{"access_token":%q,"account_id":"acct-1"}}`, fakeToken))
	var acct string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acct = r.Header.Get("ChatGPT-Account-Id")
		if r.Header.Get("Authorization") != "Bearer "+fakeToken {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"plan_type":"plus","rate_limit":{"allowed":true,"limit_reached":false,
			"primary_window":{"used_percent":12,"limit_window_seconds":18000,"reset_after_seconds":100,"reset_at":1797000000},
			"secondary_window":{"used_percent":40,"limit_window_seconds":604800,"reset_after_seconds":100,"reset_at":1797500000}},
			"credits":{"has_credits":true,"unlimited":false,"balance":"25.5"}}`)
	}))
	defer srv.Close()
	l, err := (&CodexReader{Home: home, URL: srv.URL}).Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acct != "acct-1" || l.Plan == nil || *l.Plan != "Plus" || len(l.Windows) != 2 {
		t.Fatalf("limits = %+v acct=%q", l, acct)
	}
	if w := l.Windows[0]; w.Label != "Session" || w.UsedPercent != 12 || w.WindowMinutes != 300 || w.ResetsAt.Unix() != 1797000000 {
		t.Fatalf("primary = %+v", w)
	}
	if w := l.Windows[1]; w.Label != "Week" || w.Kind != "weekly" {
		t.Fatalf("secondary = %+v", w)
	}
	if len(l.Balances) != 1 || *l.Balances[0].Remaining != 25.5 {
		t.Fatalf("balances = %+v", l.Balances)
	}

	writeFile(t, filepath.Join(home, ".codex", "auth.json"), `{"OPENAI_API_KEY":"sk-test"}`)
	l, err = (&CodexReader{Home: home, URL: srv.URL}).Read(context.Background())
	if err != nil || l.Status != "not_reported" {
		t.Fatalf("api key: %+v %v", l, err)
	}
}

func TestHelperCodexAppServer(t *testing.T) {
	if os.Getenv("ACORN_FAKE_CODEX") != "1" {
		return
	}
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	lines := 0
	for lines < 3 {
		n, err := os.Stdin.Read(tmp)
		if err != nil {
			break
		}
		buf = append(buf, tmp[:n]...)
		for {
			i := strings.IndexByte(string(buf), '\n')
			if i < 0 {
				break
			}
			line := string(buf[:i])
			buf = buf[i+1:]
			lines++
			switch {
			case strings.Contains(line, `"initialize"`):
				fmt.Println(`{"method":"some/notification","params":{}}`)
				fmt.Println(`{"id":1,"result":{"userAgent":"fake"}}`)
			case strings.Contains(line, `"account/rateLimits/read"`):
				if os.Getenv("HOME") == "" {
					fmt.Println(`{"id":2,"error":{"code":-1,"message":"no home"}}`)
				} else {
					fmt.Println(`{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":55,"windowDurationMins":300,"resetsAt":1797000000},"secondary":{"usedPercent":5,"windowDurationMins":10080,"resetsAt":null},"planType":"pro"}}}`)
				}
			}
		}
	}
	os.Exit(0)
}

func TestCodexReaderAppServer(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), fmt.Sprintf(`{"tokens":{"access_token":%q}}`, fakeToken))
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	bin := filepath.Join(t.TempDir(), "codex")
	writeFile(t, bin, "#!/bin/sh\nexec "+exe+" -test.run=TestHelperCodexAppServer\n")
	os.Chmod(bin, 0o755)
	r := &CodexReader{Home: home, Bin: bin, Env: append(os.Environ(), "ACORN_FAKE_CODEX=1")}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	l, err := r.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if l.Plan == nil || *l.Plan != "Pro" || len(l.Windows) != 2 || l.Windows[0].UsedPercent != 55 || l.Windows[1].ResetsAt != nil {
		t.Fatalf("limits = %+v", l)
	}
}

func TestOpenRouterReader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-or-test" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/key":
			fmt.Fprint(w, `{"data":{"label":"x","usage":3.5,"limit":10,"limit_remaining":6.5,"is_free_tier":false}}`)
		case "/credits":
			fmt.Fprint(w, `{"data":{"total_credits":20,"total_usage":7.25}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	l, err := (&OpenRouterReader{BaseURL: srv.URL, Key: "sk-or-test"}).Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Balances) != 2 || *l.Balances[0].Remaining != 12.75 || l.Balances[1].Label != "Key limit" || *l.Balances[1].Remaining != 6.5 {
		t.Fatalf("balances = %+v", l.Balances)
	}
	_, err = (&OpenRouterReader{BaseURL: srv.URL, Key: "wrong"}).Read(context.Background())
	var re *ReadError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "did not accept") {
		t.Fatalf("bad key err = %v", err)
	}
}

func TestLimitsServiceCacheAndChange(t *testing.T) {
	var reads atomic.Int32
	pct := 10.0
	src := Source{ID: "claude-acp", Name: "Claude", Kind: "acp", Read: func(ctx context.Context) (Limits, error) {
		reads.Add(1)
		return Limits{Windows: []Window{{ID: "five_hour", UsedPercent: pct}}}, nil
	}}
	failing := Source{ID: "codex-acp", Name: "Codex", Kind: "acp", Read: func(ctx context.Context) (Limits, error) {
		return Limits{}, &ReadError{Msg: "Codex is not signed in on the server.", HintText: "Sign in."}
	}}
	quiet := Source{ID: "gemini", Name: "Gemini CLI", Kind: "acp", NotReported: "Gemini CLI does not report plan limits."}
	api := Source{ID: "openai", Name: "OpenAI API", Kind: "api", NotReported: "Balance not available."}
	var changes int
	s := NewLimits(LimitsDeps{Sources: func(ctx context.Context) []Source { return []Source{api, quiet, failing, src} },
		MonthSpend: func(ctx context.Context) map[string]float64 { return map[string]float64{"openai": 1.5} },
		OnChange:   func([]Limits) { changes++ }})
	ctx := context.Background()

	out := s.All(ctx, false)
	if len(out) != 4 || out[0].ID != "claude-acp" || out[0].Status != "ok" || out[1].Status != "error" || out[2].Status != "not_reported" || out[3].Kind != "api" {
		t.Fatalf("order/status = %+v", out)
	}
	if out[1].Error == nil || out[1].Hint == nil || *out[3].MonthSpendUSD != 1.5 {
		t.Fatalf("details = %+v / %+v", out[1], out[3])
	}
	s.All(ctx, false)
	if reads.Load() != 1 {
		t.Fatalf("cached reads = %d", reads.Load())
	}
	if changes != 0 {
		t.Fatalf("changes = %d before any change", changes)
	}
	pct = 20
	out = s.All(ctx, true)
	if reads.Load() != 2 || out[0].Windows[0].UsedPercent != 20 || changes != 1 {
		t.Fatalf("forced: reads=%d changes=%d out=%+v", reads.Load(), changes, out[0])
	}
}

func TestNoReaderPutsItsTokenIntoAnError(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"), fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q}}`, fakeToken))
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), fmt.Sprintf(`{"tokens":{"access_token":%q}}`, fakeToken))
	status := 0
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, r.Header.Get("Authorization"))
	}))
	defer echo.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	fails := func(url string) {
		t.Helper()
		for name, r := range map[string]interface {
			Read(context.Context) (Limits, error)
		}{
			"claude": &ClaudeReader{Home: home, URL: url}, "codex": &CodexReader{Home: home, URL: url},
			"openrouter": &OpenRouterReader{BaseURL: url, Key: fakeToken},
		} {
			if _, err := r.Read(t.Context()); err == nil || strings.Contains(errText(err), fakeToken) {
				t.Errorf("%s, status %d: %v", name, status, err)
			}
		}
	}
	for _, status = range []int{200, 401, 429, 500} {
		fails(echo.URL)
	}
	fails(gone.URL)
	if _, err := fakeAntigravity(t, "echo broken >&2; exit 1").Read(t.Context()); err == nil || strings.Contains(errText(err), fakeToken) {
		t.Errorf("antigravity: %v", err)
	}
}
