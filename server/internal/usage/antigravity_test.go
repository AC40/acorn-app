package usage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What Antigravity 1.6.2 printed, shortened.
const antigravityOutput = `{"conversation_id":"","status":"SUCCESS","response":"…","command":{"name":"usage","data":{"description":"…","groups":[
	{"name":"Gemini Models","buckets":[
		{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.75,"reset_time":"2027-01-01T12:34:31Z"},
		{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0,"reset_time":"2026-12-26T16:47:04Z"}]},
	{"name":"Claude and GPT models","buckets":[
		{"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-30T00:16:18Z"},
		{"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1}]}]}}}`

// fakeAntigravity is a program that runs script, and a home with a sign-in.
func fakeAntigravity(t *testing.T, script string) *AntigravityReader {
	t.Helper()
	home, bin := t.TempDir(), filepath.Join(t.TempDir(), "antigravity")
	writeFile(t, filepath.Join(home, antigravityToken), fakeToken)
	writeFile(t, bin, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return &AntigravityReader{Home: home, Bin: bin, Env: []string{"PATH=" + os.Getenv("PATH")}}
}

func TestAntigravityReader(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	r := fakeAntigravity(t, `
echo "$HOME" > '`+seen+`'
[ "$3 $4" = "usage --json" ] && [ "$AGY_CLI_DISABLE_AUTO_UPDATE" = true ] || exit 3
[ "$(cat "$HOME/`+antigravityToken+`")" = `+fakeToken+` ] || exit 4
touch "$HOME/.gemini/litter"
cat <<'EOF'
`+antigravityOutput+`
EOF`)
	l, err := r.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id, label, kind string
		used            float64
		minutes         int
		resets          string
	}{
		{"gemini-5h", "Gemini session", "session", 100, 300, "2026-12-26T16:47:04Z"},
		{"gemini-weekly", "Gemini week", "weekly", 25, 10080, "2027-01-01T12:34:31Z"},
		{"3p-5h", "Claude and GPT session", "session", 0, 300, ""},
		{"3p-weekly", "Claude and GPT week", "weekly", 50, 10080, "2026-12-30T00:16:18Z"},
	}
	if l.Status != "ok" || len(l.Windows) != len(want) {
		t.Fatalf("limits = %+v", l)
	}
	for i, x := range want {
		w, resets := l.Windows[i], ""
		if w.ResetsAt != nil {
			resets = w.ResetsAt.Format(time.RFC3339)
		}
		if w.ID != x.id || w.Label != x.label || w.Kind != x.kind || w.UsedPercent != x.used || w.WindowMinutes != x.minutes || resets != x.resets {
			t.Errorf("window %d = %+v, want %+v", i, w, x)
		}
	}
	// The user's home stays as it was, and the other one is gone.
	if _, err := os.Stat(filepath.Join(r.Home, ".gemini", "litter")); err == nil {
		t.Error("the program wrote into the user's home")
	}
	b, _ := os.ReadFile(seen)
	if home := strings.TrimSpace(string(b)); home == "" || home == r.Home {
		t.Errorf("home of the program = %q", home)
	} else if _, err := os.Stat(home); err == nil {
		t.Error("the home of the program is still there")
	}
	if b, _ := os.ReadFile(filepath.Join(r.Home, antigravityToken)); string(b) != fakeToken {
		t.Error("the sign-in is gone")
	}
}

func TestAntigravitySignInOutsideOfFiles(t *testing.T) {
	// No file: the program looks into the keychain, with the real home.
	r := fakeAntigravity(t, `[ -z "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" ] && [ -e "$HOME/real" ] && echo '`+strings.ReplaceAll(antigravityOutput, "\n", " ")+`'`)
	if err := os.Remove(filepath.Join(r.Home, antigravityToken)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(r.Home, "real"), "")
	if l, err := r.Read(t.Context()); err != nil || len(l.Windows) != 4 {
		t.Fatalf("keychain: %+v %v", l, err)
	}
	r.Env = append(r.Env, "GEMINI_API_KEY=not-real")
	if l, err := r.Read(t.Context()); err != nil || l.Status != "not_reported" || l.Hint == nil {
		t.Fatalf("API key: %+v %v", l, err)
	}
}

func TestAntigravityErrors(t *testing.T) {
	for name, x := range map[string]struct{ script, msg, hint string }{
		"signed out":  {`echo "Error: Please sign in to view account usage. Launch the CLI without arguments to sign in." >&2; exit 1`, "did not accept", "Sign in"},
		"old version": {`echo 'Error: unexpected argument "usage".' >&2; exit 1`, "This version", "Update Antigravity"},
		"no network":  {`echo "Error: retrieving quota summary: connection refused" >&2; exit 1`, "right now", "few minutes"},
		"not JSON":    {`echo Hello`, "does not know", "Update Acorn"},
		"no command":  {`echo '{"status":"SUCCESS"}'`, "does not know", "Update Acorn"},
		"failed":      {`echo '{"status":"ERROR","command":{}}'`, "right now", "few minutes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := fakeAntigravity(t, x.script).Read(t.Context())
			var re *ReadError
			if !errors.As(err, &re) || !strings.Contains(re.Msg, x.msg) || !strings.Contains(re.HintText, x.hint) {
				t.Fatalf("err = %#v", err)
			}
		})
	}
	var re *ReadError
	r := fakeAntigravity(t, "exec sleep 20")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := r.Read(ctx); !errors.As(err, &re) || !strings.Contains(re.Msg, "too long") {
		t.Fatalf("slow: %v", err)
	}
	r.Bin += "-gone"
	if _, err := r.Read(t.Context()); !errors.As(err, &re) || !strings.Contains(re.Msg, "Could not start") {
		t.Fatalf("no program: %v", err)
	}
}

func TestAntigravityOddLimits(t *testing.T) {
	l, err := antigravityLimits([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Models","buckets":[
		{"id":"unknown","window":"5h","reset_time":"2027-01-01T00:00:00Z"},
		{"name":"Monthly Limit Remaining","window":"monthly","remaining_fraction":-0.5,"reset_time":"soon"}]}]}}}`))
	if err != nil || len(l.Windows) != 1 {
		t.Fatalf("limits = %+v %v", l, err)
	}
	if w := l.Windows[0]; w.Label != "Models Monthly Limit" || w.ID != w.Label || w.Kind != "other" || w.UsedPercent != 100 || w.ResetsAt != nil {
		t.Fatalf("window = %+v", w)
	}
	for _, groups := range []string{`[]`, `null`, `[{"name":"Gemini Models","description":"Contact your administrator for usage details.","buckets":[]}]`} {
		l, err := antigravityLimits([]byte(`{"status":"SUCCESS","command":{"data":{"groups":` + groups + `}}}`))
		if err != nil || l.Status != "not_reported" || l.Hint == nil {
			t.Errorf("%s: %+v %v", groups, l, err)
		}
	}
}
