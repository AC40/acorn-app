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
	"strings"
	"time"
)

// ClaudeUsageURL is the endpoint the Claude CLI's /usage reads.
const ClaudeUsageURL = "https://api.anthropic.com/api/oauth/usage"

// ClaudeReader reads the plan limits of the Claude subscription the
// agent home is signed in to. It only reads the stored sign-in; it never
// renews it (renewing would rotate the refresh token under the agent).
type ClaudeReader struct {
	Home   string // agent HOME with .claude/.credentials.json
	URL    string // default ClaudeUsageURL
	Client *http.Client
	Now    func() time.Time
}

type claudeCreds struct {
	ClaudeAiOauth *struct {
		AccessToken      string `json:"accessToken"`
		ExpiresAt        int64  `json:"expiresAt"` // ms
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
	// Limits is the newer list form; model-scoped weekly limits are only
	// here ("weekly_scoped" with scope.model.display_name).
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
		MonthlyLimit *float64 `json:"monthly_limit"` // cents
		UsedCredits  *float64 `json:"used_credits"`  // cents
		Utilization  *float64 `json:"utilization"`
	} `json:"extra_usage"`
}

// Read implements Source.Read.
func (c *ClaudeReader) Read(ctx context.Context) (Limits, error) {
	raw, err := os.ReadFile(filepath.Join(c.Home, ".claude", ".credentials.json"))
	if err != nil {
		return Limits{}, &ReadError{Msg: "Claude is not signed in on the server.", HintText: "Sign in to Claude in Settings › Agents and keys."}
	}
	var cr claudeCreds
	if json.Unmarshal(raw, &cr) != nil || cr.ClaudeAiOauth == nil || cr.ClaudeAiOauth.AccessToken == "" {
		return Limits{Status: "not_reported", Hint: ptr("Claude runs with an API key here, which has no plan limits.")}, nil
	}
	o := cr.ClaudeAiOauth
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	if o.ExpiresAt > 0 && time.UnixMilli(o.ExpiresAt).Before(now) {
		return Limits{}, &ReadError{Msg: "The Claude sign-in needs renewing.", HintText: "It renews by itself on the next Claude turn; then the limits show again."}
	}
	url := c.URL
	if url == "" {
		url = ClaudeUsageURL
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return Limits{}, err
	}
	req.Header.Set("Authorization", "Bearer "+o.AccessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "acorn")
	body, status, err := doGet(c.Client, req)
	if err != nil {
		return Limits{}, &ReadError{Msg: "Could not reach Claude to read the limits.", HintText: "Check the server's internet connection.", Cause: err}
	}
	switch {
	case status == 401 || status == 403:
		return Limits{}, &ReadError{Msg: "Claude did not accept the stored sign-in.", HintText: "Sign in to Claude again in Settings › Agents and keys.", Cause: fmt.Errorf("status %d", status)}
	case status == 429:
		return Limits{}, &ReadError{Msg: "Claude asked to wait before reading the limits again.", HintText: "Try again in a few minutes.", Cause: errors.New("status 429")}
	case status != 200:
		return Limits{}, &ReadError{Msg: "Claude could not report the limits right now.", HintText: "Try again in a few minutes.", Cause: fmt.Errorf("status %d", status)}
	}
	var u claudeUsage
	if err := json.Unmarshal(body, &u); err != nil {
		return Limits{}, &ReadError{Msg: "Claude sent limits in a form Acorn does not know.", HintText: "Update Acorn.", Cause: err}
	}
	l := Limits{Status: "ok", Plan: claudePlan(o.SubscriptionType, o.RateLimitTier)}
	add := func(id, label, kind string, mins int, w *claudeWindow) {
		if w == nil || w.used() == nil {
			return
		}
		l.Windows = append(l.Windows, Window{ID: id, Label: label, Kind: kind, UsedPercent: clamp(*w.used()),
			ResetsAt: parseTime(w.ResetsAt), WindowMinutes: mins})
	}
	if u.FiveHour == nil && u.SevenDay != nil {
		// No session runs now: nothing of it is used, and it has no reset
		// time until the next message starts one.
		l.Windows = append(l.Windows, Window{ID: "five_hour", Label: "Session", Kind: "session", WindowMinutes: 300})
	}
	add("five_hour", "Session", "session", 300, u.FiveHour)
	add("seven_day", "Week", "weekly", 7*24*60, u.SevenDay)
	add("seven_day_opus", "Opus week", "weekly", 7*24*60, u.SevenDayOpus)
	add("seven_day_sonnet", "Sonnet week", "weekly", 7*24*60, u.SevenDaySonnet)
	for _, m := range u.ModelScoped {
		if m.DisplayName == "" || m.Utilization == nil {
			continue
		}
		id := "model_" + strings.ToLower(strings.ReplaceAll(m.DisplayName, " ", "_"))
		if has(l.Windows, id) {
			continue
		}
		add(id, m.DisplayName+" week", "weekly", 7*24*60, &claudeWindow{Utilization: m.Utilization, ResetsAt: m.ResetsAt})
	}
	for _, x := range u.Limits {
		if x.Kind != "weekly_scoped" || x.Scope == nil || x.Scope.Model == nil || x.Scope.Model.DisplayName == "" {
			continue
		}
		pct := x.PercentPrecise
		if pct == nil {
			pct = x.Percent
		}
		name := x.Scope.Model.DisplayName
		id := "model_" + strings.ToLower(strings.ReplaceAll(name, " ", "_"))
		if pct == nil || has(l.Windows, id) {
			continue
		}
		add(id, name+" week", "weekly", 7*24*60, &claudeWindow{Utilization: pct, ResetsAt: x.ResetsAt})
	}
	if x := u.ExtraUsage; x != nil && x.IsEnabled {
		// Extra usage beyond the plan, paid by the month. Only the share is
		// shown: the units of the amounts are not documented.
		var pct *float64
		if x.MonthlyLimit != nil && *x.MonthlyLimit > 0 && x.UsedCredits != nil {
			pct = ptr(*x.UsedCredits / *x.MonthlyLimit * 100)
		} else if x.Utilization != nil {
			pct = x.Utilization
		}
		if pct != nil {
			l.Windows = append(l.Windows, Window{ID: "extra_usage", Label: "Extra usage", Kind: "monthly", UsedPercent: clamp(*pct)})
		}
	}
	return l, nil
}

func has(ws []Window, id string) bool {
	for _, w := range ws {
		if w.ID == id {
			return true
		}
	}
	return false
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

func clamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func parseTime(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	for _, f := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(f, *s); err == nil {
			t = t.UTC()
			return &t
		}
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

// doGet runs a request and reads at most 1 MB of the answer.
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

// scrubURLError keeps only the cause of a transport error (it never holds
// headers, but the URL may carry a query; Acorn sends none).
func scrubURLError(err error) error {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner
		}
	}
	return err
}
