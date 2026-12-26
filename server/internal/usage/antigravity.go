package usage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

// antigravityToken is where Antigravity keeps its Google sign-in, relative to HOME.
const antigravityToken = ".gemini/antigravity-cli/antigravity-oauth-token"

// AntigravityReader reads the quota of the Google account Antigravity is
// signed in with. It asks `antigravity usage --json`, which renews the sign-in
// itself and does not start a conversation.
type AntigravityReader struct {
	Home string   // agent HOME with .gemini
	Bin  string   // Antigravity's program
	Env  []string // of the program
}

// antigravityUsage is what the command prints. A group of models shares its
// buckets: one for five hours and one for the week.
type antigravityUsage struct {
	Status  string `json:"status"`
	Command *struct {
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID     string `json:"id"`
					Name   string `json:"name"`
					Window string `json:"window"` // 5h, weekly
					// RemainingFraction is 0 for a used up bucket, and
					// missing when Google does not say.
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         *string  `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// Read implements Source.Read.
func (r *AntigravityReader) Read(ctx context.Context) (Limits, error) {
	tmp, err := os.MkdirTemp("", "acorn-antigravity-")
	if err != nil {
		return Limits{}, err
	}
	defer os.RemoveAll(tmp)
	// Without this the program replaces itself with a newer version, below the
	// bots that run it. Acorn updates agents itself.
	env := append(slices.Clip(r.Env), "HOME="+r.Home, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	token, err := filepath.Abs(filepath.Join(r.Home, antigravityToken))
	if err != nil {
		return Limits{}, err
	}
	if _, err := os.Stat(token); err == nil {
		// Each start writes its skills and databases into the home, so it gets
		// one to throw away, with a link to the sign-in.
		link := filepath.Join(tmp, antigravityToken)
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			return Limits{}, err
		}
		if err := os.Symlink(token, link); err != nil {
			return Limits{}, err
		}
		env = append(env, "HOME="+tmp, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	} else if slices.ContainsFunc(r.Env, func(kv string) bool {
		k, v, _ := strings.Cut(kv, "=")
		return v != "" && (k == "GEMINI_API_KEY" || k == "GOOGLE_API_KEY")
	}) {
		return Limits{Status: "not_reported", Hint: domain.Ptr("Antigravity runs with an API key here, which has no plan limits.")}, nil
	} // else the sign-in may be in the keychain, which needs the real home

	cmd := exec.CommandContext(ctx, r.Bin, "--log-file", filepath.Join(tmp, "usage.log"), "usage", "--json")
	cmd.Env = env
	cmd.Dir = tmp
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return Limits{}, antigravityError(ctx, err)
	}
	return antigravityLimits(out)
}

func antigravityError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &ReadError{Msg: "Antigravity took too long to report the limits.", HintText: "Try again in a few minutes.", Cause: ctx.Err()}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return &ReadError{Msg: "Could not start Antigravity to read the limits.", HintText: "Reinstall Antigravity in Settings › Brains.", Cause: err}
	}
	said, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
	cause := errors.New(domain.Truncate(said, 200))
	switch {
	case strings.Contains(strings.ToLower(said), "sign in"):
		return &ReadError{Msg: "Antigravity did not accept the stored sign-in.", HintText: "Sign in to Antigravity again in Settings › Brains.", Cause: cause}
	case strings.Contains(said, `unexpected argument "usage"`), strings.Contains(said, "not defined"):
		return &ReadError{Msg: "This version of Antigravity cannot report its limits.", HintText: "Update Antigravity in Settings › Brains.", Cause: cause}
	}
	return &ReadError{Msg: "Antigravity could not report the limits right now.", HintText: "Try again in a few minutes.", Cause: cause}
}

func antigravityLimits(out []byte) (Limits, error) {
	var u antigravityUsage
	if err := json.Unmarshal(out, &u); err != nil || u.Command == nil {
		return Limits{}, &ReadError{Msg: "Antigravity sent limits in a form Acorn does not know.", HintText: "Update Acorn.", Cause: err}
	}
	if u.Status != "SUCCESS" {
		return Limits{}, &ReadError{Msg: "Antigravity could not report the limits right now.", HintText: "Try again in a few minutes.", Cause: errors.New("status " + u.Status)}
	}
	l := Limits{Status: "ok"}
	for _, g := range u.Command.Data.Groups {
		// "Gemini Models", "Claude and GPT models"
		group := strings.TrimSpace(g.Name)
		if n := len(group) - len(" models"); n > 0 && strings.EqualFold(group[n:], " models") {
			group = group[:n]
		}
		var wins []Window
		for _, b := range g.Buckets {
			if b.RemainingFraction == nil {
				continue
			}
			w := Window{ID: b.ID, Kind: "other", UsedPercent: clamp((1 - *b.RemainingFraction) * 100), ResetsAt: parseTime(b.ResetTime)}
			name := strings.TrimSuffix(b.Name, " Remaining")
			switch b.Window {
			case "5h":
				name, w.Kind, w.WindowMinutes = "session", "session", 5*60
			case "weekly":
				name, w.Kind, w.WindowMinutes = "week", "weekly", 7*24*60
			}
			w.Label = strings.TrimSpace(group + " " + name)
			if w.ID == "" {
				w.ID = w.Label
			}
			wins = append(wins, w)
		}
		// The session first, as with the other agents.
		slices.SortStableFunc(wins, func(a, b Window) int { return antigravityOrder(a) - antigravityOrder(b) })
		l.Windows = append(l.Windows, wins...)
	}
	if len(l.Windows) == 0 { // accounts of some companies
		return Limits{Status: "not_reported", Hint: domain.Ptr("Google does not report what is left for this Antigravity account.")}, nil
	}
	return l, nil
}

func antigravityOrder(w Window) int {
	return slices.Index([]string{"session", "weekly", "other"}, w.Kind)
}
