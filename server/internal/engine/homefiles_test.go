package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/files"
)

// The server puts files into the home of a bot, and the bot owns that folder:
// it can turn a part of it into a link that leads out of its sandbox.
func TestFilesForABotDoNotFollowItsLinks(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	fm := files.New(e.dir)
	ada, bob := e.bot("ada", domain.BotPermissions{}), e.bot("bob", domain.BotPermissions{})
	home, err := fm.EnsureHome(ada.Handle)
	if err != nil {
		t.Fatal(err)
	}
	other, err := fm.EnsureHome(bob.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "plan.txt"), []byte("the plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	up, err := fm.SaveUpload("notes.txt", strings.NewReader("the notes"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.CreateUpload(e.ctx, up); err != nil {
		t.Fatal(err)
	}
	m := engine.MessageInput{Text: "read these", Attachments: []domain.AttachmentRef{up.AttachmentRef},
		Mentions: []domain.Mention{{Kind: domain.MentionFile, ID: "bot:" + bob.ID + ":/plan.txt", Label: "plan.txt"}}}

	_, req := e.send(ada, m)
	for folder, text := range map[string]string{"uploads": "the notes", "mentions": "the plan"} {
		l, err := filepath.Glob(filepath.Join(home, folder, "*"))
		if err != nil || len(l) != 1 || !strings.Contains(fakeruntime.PromptText(req), l[0]) {
			t.Fatalf("%s: %v %v, prompt:\n%s", folder, l, err, fakeruntime.PromptText(req))
		}
		if b, _ := os.ReadFile(l[0]); string(b) != text {
			t.Fatalf("%s holds %q", folder, b)
		}
	}

	outside := t.TempDir()
	for _, folder := range []string{"uploads", "mentions"} {
		if err := os.RemoveAll(filepath.Join(home, folder)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home, folder)); err != nil {
			t.Fatal(err)
		}
	}
	_, req = e.send(ada, m)
	if l, _ := os.ReadDir(outside); len(l) != 0 {
		t.Errorf("written outside the home: %v", l)
	}
	if n := strings.Count(fakeruntime.PromptText(req), "could not be copied"); n != 2 {
		t.Errorf("the bot was told %d times that a file is missing:\n%s", n, fakeruntime.PromptText(req))
	}
}
