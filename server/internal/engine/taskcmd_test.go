package engine_test

import (
	"os"
	"path/filepath"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/files"
)

// The server writes the log of a command, and the folder belongs to the bot:
// a link it puts there must not lead the server to another file.
func TestCommandLogDoesNotFollowALinkOfTheBot(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Title: "One", Command: "echo made"}, {Title: "Two", Command: "echo made"}, {Title: "Three", Command: "echo made"}}}}, nil)
	b := te.bot("ada", taskPerms)
	b.ApprovalPreset = domain.PresetCareful
	if err := te.store.UpdateBot(te.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	te.say(b, "split")
	te.waitFor("the commands wait for a yes", func() bool { return te.states(b) == "waiting,waiting,waiting" })
	ts := te.all(b)
	folder := func(i int) string { return filepath.Join(files.New(te.dir).HomeDir("ada"), "tasks", ts[i].ID) }
	outside := t.TempDir()
	profile := filepath.Join(outside, "profile")
	if err := os.WriteFile(profile, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 2} {
		if err := os.MkdirAll(folder(i), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(folder(1)), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		os.Symlink(profile, filepath.Join(folder(0), "output.log")),
		os.Symlink(outside, folder(1)), // the whole folder is a link
		os.Link(profile, filepath.Join(folder(2), "output.log")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range ts {
		if _, err := te.appr.Decide(te.ctx, *x.ApprovalID, domain.DecisionAllowOnce, "", "test"); err != nil {
			t.Fatal(err)
		}
	}
	te.waitFor("done", func() bool { return te.states(b) == "done,done,done" })
	if raw, _ := os.ReadFile(profile); string(raw) != "mine" {
		t.Errorf("a file outside the home holds %q", raw)
	}
	if l, _ := os.ReadDir(outside); len(l) != 1 {
		t.Errorf("written outside the home: %v", l)
	}
	for _, x := range te.all(b) {
		if domain.Deref(x.Result) != "made" {
			t.Errorf("%s: result %q", x.Title, domain.Deref(x.Result))
		}
	}
	for _, i := range []int{0, 2} {
		if raw, _ := os.ReadFile(filepath.Join(folder(i), "output.log")); string(raw) != "made\n" {
			t.Errorf("log %q", raw)
		}
	}
}
