package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

const ClaudeUsageURL = "https://api.anthropic.com/api/oauth/usage"

// ClaudeReader reads the plan limits of the Claude subscription the
// agent home is signed in to. It only reads the stored sign-in; it never
// renews it (renewing would rotate the refresh token under the agent).
type ClaudeReader struct {
	Home   string
	URL    string
	Client *http.Client
}

type claudeCreds struct {
	ClaudeAiOauth *struct {
		AccessToken      string `json:"accessToken"`
		ExpiresAt        int64  `json:"expiresAt"`
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
	} `json:"claudeAiOauth"`
}

type claudeWindow struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           *string  `json:"resets_at"`
}

func (w *claudeWindow) used() *float64 {
	if w.UtilizationPrecise != nil {
		return w.UtilizationPrecise
	}
	return w.Utilization
}

type claudeUsage struct {
	FiveHour       *claudeWindow `json:"five_hour"`
	SevenDay       *claudeWindow `json:"seven_day"`
	SevenDayOpus   *claudeWindow `json:"seven_day_opus"`
	SevenDaySonnet *claudeWindow `json:"seven_day_sonnet"`
	ModelScoped    []struct {
		DisplayName string   `json:"display_name"`
		Utilization *float64 `json:"utilization"`
		ResetsAt    *string  `json:"resets_at"`
	} `json:"model_scoped"`
	Limits []struct {
		Kind           string   `json:"kind"`
		Percent        *float64 `json:"percent"`
		PercentPrecise *float64 `json:"percent_precise"`
		ResetsAt       *string  `json:"resets_at"`
		ScopeKey       string   `json:"scope_key"`
		Scope          *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	} `json:"limits"`
	ExtraUsage *struct {
		IsEnabled    bool     `json:"is_enabled"`
		MonthlyLimit *float64 `json:"monthly_limit"`
		UsedCredits  *float64 `json:"used_credits"`
		Utilization  *float64 `json:"utilization"`
	} `json:"extra_usage"`
}

func (c *ClaudeReader) Read(ctx context.Context) (Limits, error) {
	raw, err := os.ReadFile(filepath.Join(c.Home, ".claude", ".credentials.json"))
	if err != nil {
		return Limits{}, &ReadError{Msg: "Claude is not signed in on the server.", HintText: "Sign in to Claude in Settings › Brains."}
	}
	var cr claudeCreds
	if json.Unmarshal(raw, &cr) != nil || cr.ClaudeAiOauth == nil || cr.ClaudeAiOauth.AccessToken == "" {
		return Limits{Status: "not_reported", Hint: domain.Ptr("Claude runs with an API key here, which has no plan limits.")}, nil
	}
	o := cr.ClaudeAiOauth
	if o.ExpiresAt > 0 && time.UnixMilli(o.ExpiresAt).Before(time.Now()) {
		return Limits{}, &ReadError{Msg: "The Claude sign-in needs renewing.", HintText: "It renews by itself on the next Claude turn; then the limits show again."}
	}
	u, err := c.fetch(ctx, o.AccessToken)
	if err != nil {
		return Limits{}, err
	}
	return Limits{Status: "ok", Plan: claudePlan(o.SubscriptionType, o.RateLimitTier), Windows: claudeWindows(u)}, nil
}

func (c *ClaudeReader) fetch(ctx context.Context, token string) (u claudeUsage, err error) {
	url := c.URL
	if url == "" {
		url = ClaudeUsageURL
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return u, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "acorn")
	body, status, err := doGet(c.Client, req)
	if err != nil {
		return u, &ReadError{Msg: "Could not reach Claude to read the limits.", HintText: "Check the server's internet connection.", Cause: err}
	}
	switch {
	case status == 401 || status == 403:
		return u, &ReadError{Msg: "Claude did not accept the stored sign-in.", HintText: "Sign in to Claude again in Settings › Brains.", Cause: fmt.Errorf("status %d", status)}
	case status == 429:
		return u, &ReadError{Msg: "Claude asked to wait before reading the limits again.", HintText: "Try again in a few minutes.", Cause: errors.New("status 429")}
	case status != 200:
		return u, &ReadError{Msg: "Claude could not report the limits right now.", HintText: "Try again in a few minutes.", Cause: fmt.Errorf("status %d", status)}
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return u, &ReadError{Msg: "Claude sent limits in a form Acorn does not know.", HintText: "Update Acorn.", Cause: err}
	}
	return u, nil
}

func claudeWindows(u claudeUsage) []Window {
	const week = 7 * 24 * 60
	var out []Window
	add := func(id, label, kind string, mins int, w *claudeWindow) {
		if w == nil || w.used() == nil {
			return
		}
		out = append(out, Window{ID: id, Label: label, Kind: kind, UsedPercent: clamp(*w.used()),
			ResetsAt: parseTime(w.ResetsAt), WindowMinutes: mins})
	}
	addModel := func(name string, w *claudeWindow) {
		id := "model_" + strings.ToLower(strings.ReplaceAll(name, " ", "_"))
		if name == "" || slices.ContainsFunc(out, func(x Window) bool { return x.ID == id }) {
			return
		}
		add(id, name+" week", "weekly", week, w)
	}
	if u.FiveHour == nil && u.SevenDay != nil {
		out = append(out, Window{ID: "five_hour", Label: "Session", Kind: "session", WindowMinutes: 300})
	}
	add("five_hour", "Session", "session", 300, u.FiveHour)
	add("seven_day", "Week", "weekly", week, u.SevenDay)
	add("seven_day_opus", "Opus week", "weekly", week, u.SevenDayOpus)
	add("seven_day_sonnet", "Sonnet week", "weekly", week, u.SevenDaySonnet)
	for _, m := range u.ModelScoped {
		addModel(m.DisplayName, &claudeWindow{Utilization: m.Utilization, ResetsAt: m.ResetsAt})
	}
	for _, x := range u.Limits {
		if x.Kind == "weekly_scoped" && x.Scope != nil && x.Scope.Model != nil {
			addModel(x.Scope.Model.DisplayName, &claudeWindow{Utilization: x.Percent, UtilizationPrecise: x.PercentPrecise, ResetsAt: x.ResetsAt})
		}
	}
	if x := u.ExtraUsage; x != nil && x.IsEnabled {
		pct := x.Utilization
		if x.MonthlyLimit != nil && *x.MonthlyLimit > 0 && x.UsedCredits != nil {
			pct = domain.Ptr(*x.UsedCredits / *x.MonthlyLimit * 100)
		}
		if pct != nil {
			out = append(out, Window{ID: "extra_usage", Label: "Extra usage", Kind: "monthly", UsedPercent: clamp(*pct)})
		}
	}
	return out
}

func claudePlan(sub, tier string) *string {
	s := strings.ToLower(sub)
	var p string
	switch {
	case s == "max" && strings.Contains(tier, "20x"):
		p = "Max 20×"
	case s == "max" && strings.Contains(tier, "5x"):
		p = "Max 5×"
	case s != "":
		p = strings.ToUpper(s[:1]) + s[1:]
	default:
		return nil
	}
	return &p
}

func clamp(v float64) float64 { return min(max(v, 0), 100) }

func parseTime(s *string) *time.Time {
	if s == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return nil
	}
	return domain.Ptr(t.UTC())
}

func doGet(c *http.Client, req *http.Request) ([]byte, int, error) {
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, 0, scrubURLError(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return b, resp.StatusCode, err
}

func scrubURLError(err error) error {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner
		}
	}
	return err
}
