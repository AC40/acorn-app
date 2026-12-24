package usage

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CodexUsageURL is the ChatGPT endpoint Codex reads its rate limits from.
const CodexUsageURL = "https://chatgpt.com/backend-api/wham/usage"

// CodexReader reads the rate limits of the ChatGPT plan Codex is signed in
// with. With Bin (the codex CLI) it asks `codex app-server`, which renews
// the sign-in itself; without it, it calls the usage endpoint with the
// stored token (read only).
type CodexReader struct {
	Home    string // agent HOME with .codex/auth.json
	Bin     string // codex CLI; "" = use HTTP
	Env     []string
	URL     string // default CodexUsageURL
	Client  *http.Client
	Version string
}

type codexWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins *int    `json:"windowDurationMins"`
	ResetsAt           *int64  `json:"resetsAt"` // unix seconds
}

type codexSnapshot struct {
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
	PlanType  *string      `json:"planType"`
	Credits   *struct {
		HasCredits bool    `json:"hasCredits"`
		Unlimited  bool    `json:"unlimited"`
		Balance    *string `json:"balance"`
	} `json:"credits"`
}

// Read implements Source.Read.
func (c *CodexReader) Read(ctx context.Context) (Limits, error) {
	auth, err := os.ReadFile(filepath.Join(c.Home, ".codex", "auth.json"))
	if err != nil {
		return Limits{}, &ReadError{Msg: "Codex is not signed in on the server.", HintText: "Sign in to Codex in Settings › Agents and keys."}
	}
	var a struct {
		APIKey *string `json:"OPENAI_API_KEY"`
		Tokens *struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	_ = json.Unmarshal(auth, &a)
	if a.Tokens == nil || a.Tokens.AccessToken == "" {
		if a.APIKey != nil && *a.APIKey != "" {
			return Limits{Status: "not_reported", Hint: ptr("Codex runs with an API key here, which has no plan limits.")}, nil
		}
		return Limits{}, &ReadError{Msg: "Codex is not signed in on the server.", HintText: "Sign in to Codex in Settings › Agents and keys."}
	}
	var snap codexSnapshot
	if c.Bin != "" {
		snap, err = c.appServer(ctx)
	} else {
		snap, err = c.http(ctx, a.Tokens.AccessToken, a.Tokens.AccountID)
	}
	if err != nil {
		return Limits{}, err
	}
	return codexLimits(snap), nil
}

func codexLimits(s codexSnapshot) Limits {
	l := Limits{Status: "ok"}
	if s.PlanType != nil && *s.PlanType != "" {
		p := strings.ToUpper((*s.PlanType)[:1]) + (*s.PlanType)[1:]
		l.Plan = &p
	}
	add := func(id string, w *codexWindow) {
		if w == nil {
			return
		}
		mins := 0
		if w.WindowDurationMins != nil {
			mins = *w.WindowDurationMins
		}
		label, kind := windowLabel(id, mins)
		win := Window{ID: id, Label: label, Kind: kind, UsedPercent: clamp(w.UsedPercent), WindowMinutes: mins}
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			t := time.Unix(*w.ResetsAt, 0).UTC()
			win.ResetsAt = &t
		}
		l.Windows = append(l.Windows, win)
	}
	add("primary", s.Primary)
	add("secondary", s.Secondary)
	if cr := s.Credits; cr != nil && cr.HasCredits && !cr.Unlimited && cr.Balance != nil {
		var v float64
		if _, err := fmt.Sscan(*cr.Balance, &v); err == nil {
			l.Balances = append(l.Balances, Balance{Currency: "credits", Remaining: &v, Label: "Credits"})
		}
	}
	return l
}

// windowLabel names a window by its length.
func windowLabel(id string, mins int) (label, kind string) {
	switch {
	case mins > 0 && mins <= 24*60:
		return "Session", "session"
	case mins >= 6*24*60 && mins <= 8*24*60:
		return "Week", "weekly"
	case mins >= 28*24*60:
		return "Month", "monthly"
	}
	if id == "primary" {
		return "Short window", "other"
	}
	return "Long window", "other"
}

// appServer asks `codex app-server` over stdio (JSON-RPC, one message per
// line): initialize, then account/rateLimits/read.
func (c *CodexReader) appServer(ctx context.Context) (codexSnapshot, error) {
	cmd := exec.CommandContext(ctx, c.Bin, "app-server")
	env := c.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(env, "HOME="+c.Home)
	cmd.Dir = c.Home
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return codexSnapshot{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return codexSnapshot{}, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return codexSnapshot{}, &ReadError{Msg: "Could not start Codex to read the limits.", HintText: "Reinstall Codex in Settings › Agents and keys.", Cause: err}
	}
	defer func() {
		_ = in.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	send := func(v any) error {
		b, _ := json.Marshal(v)
		_, err := in.Write(append(b, '\n'))
		return err
	}
	version := c.Version
	if version == "" {
		version = "dev"
	}
	if err := send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"clientInfo": map[string]any{"name": "acorn", "title": "Acorn", "version": version}}}); err != nil {
		return codexSnapshot{}, err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	for sc.Scan() {
		var m struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.ID == nil || m.Method != "" {
			continue // notifications and requests from the server
		}
		if m.Error != nil {
			msg := strings.ToLower(m.Error.Message)
			if strings.Contains(msg, "auth") || strings.Contains(msg, "login") || strings.Contains(msg, "sign") {
				return codexSnapshot{}, &ReadError{Msg: "Codex did not accept the stored sign-in.", HintText: "Sign in to Codex again in Settings › Agents and keys.", Cause: errors.New(m.Error.Message)}
			}
			return codexSnapshot{}, &ReadError{Msg: "Codex could not report the limits right now.", HintText: "Try again in a few minutes.", Cause: errors.New(m.Error.Message)}
		}
		switch *m.ID {
		case 1:
			if err := send(map[string]any{"method": "initialized"}); err != nil {
				return codexSnapshot{}, err
			}
			if err := send(map[string]any{"id": 2, "method": "account/rateLimits/read"}); err != nil {
				return codexSnapshot{}, err
			}
		case 2:
			var r struct {
				RateLimits codexSnapshot `json:"rateLimits"`
			}
			if err := json.Unmarshal(m.Result, &r); err != nil {
				return codexSnapshot{}, &ReadError{Msg: "Codex sent limits in a form Acorn does not know.", HintText: "Update Acorn.", Cause: err}
			}
			return r.RateLimits, nil
		}
	}
	if ctx.Err() != nil {
		return codexSnapshot{}, &ReadError{Msg: "Codex took too long to report the limits.", HintText: "Try again in a few minutes.", Cause: ctx.Err()}
	}
	return codexSnapshot{}, &ReadError{Msg: "Codex stopped before it reported the limits.", HintText: "Try again in a few minutes.", Cause: sc.Err()}
}

// http reads the usage endpoint directly.
func (c *CodexReader) http(ctx context.Context, token, account string) (codexSnapshot, error) {
	url := c.URL
	if url == "" {
		url = CodexUsageURL
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return codexSnapshot{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if account != "" {
		req.Header.Set("ChatGPT-Account-Id", account)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "acorn")
	body, status, err := doGet(c.Client, req)
	if err != nil {
		return codexSnapshot{}, &ReadError{Msg: "Could not reach ChatGPT to read the Codex limits.", HintText: "Check the server's internet connection.", Cause: err}
	}
	switch {
	case status == 401 || status == 403:
		return codexSnapshot{}, &ReadError{Msg: "ChatGPT did not accept the stored Codex sign-in.", HintText: "It renews on the next Codex turn; if not, sign in to Codex again.", Cause: fmt.Errorf("status %d", status)}
	case status != 200:
		return codexSnapshot{}, &ReadError{Msg: "ChatGPT could not report the Codex limits right now.", HintText: "Try again in a few minutes.", Cause: fmt.Errorf("status %d", status)}
	}
	type win struct {
		UsedPercent        float64 `json:"used_percent"`
		LimitWindowSeconds int     `json:"limit_window_seconds"`
		ResetAt            int64   `json:"reset_at"`
	}
	var p struct {
		PlanType  string `json:"plan_type"`
		RateLimit *struct {
			Primary   *win `json:"primary_window"`
			Secondary *win `json:"secondary_window"`
		} `json:"rate_limit"`
		Credits *struct {
			HasCredits bool    `json:"has_credits"`
			Unlimited  bool    `json:"unlimited"`
			Balance    *string `json:"balance"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return codexSnapshot{}, &ReadError{Msg: "ChatGPT sent limits in a form Acorn does not know.", HintText: "Update Acorn.", Cause: err}
	}
	conv := func(w *win) *codexWindow {
		if w == nil {
			return nil
		}
		m := w.LimitWindowSeconds / 60
		r := w.ResetAt
		return &codexWindow{UsedPercent: w.UsedPercent, WindowDurationMins: &m, ResetsAt: &r}
	}
	s := codexSnapshot{}
	if p.PlanType != "" {
		s.PlanType = &p.PlanType
	}
	if p.RateLimit != nil {
		s.Primary, s.Secondary = conv(p.RateLimit.Primary), conv(p.RateLimit.Secondary)
	}
	if p.Credits != nil {
		s.Credits = &struct {
			HasCredits bool    `json:"hasCredits"`
			Unlimited  bool    `json:"unlimited"`
			Balance    *string `json:"balance"`
		}{p.Credits.HasCredits, p.Credits.Unlimited, p.Credits.Balance}
	}
	return s, nil
}
