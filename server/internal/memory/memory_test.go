package memory

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

var today = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

func (s *Service) must(t *testing.T, botID string, c Command) {
	t.Helper()
	if _, err := s.Run(t.Context(), botID, c, func(*Edit) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func (s *Service) file(t *testing.T, botID, path string) File {
	t.Helper()
	in, err := s.Folder(t.Context(), botID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range in.Files {
		if f.Path == path {
			return f
		}
	}
	return File{}
}

func created(p, text string) Command { return Command{Name: Create, Path: &p, FileText: &text} }

func TestTextFromOutsideIsMarked(t *testing.T) {
	t.Parallel()
	const old = "# People\n\n- Anna has the number 111\n- Ben is away (says Ben, 2026-12-01)\n"
	replace := func(old, text string) Command {
		return Command{Name: StrReplace, Path: path(prefs), OldStr: &old, NewStr: &text}
	}
	for name, c := range map[string]struct {
		cmd    Command
		writes string
		want   string
	}{
		"insert": {Command{Name: Insert, Path: path(prefs), InsertLine: domain.Ptr(3), InsertText: path("## New\n\n- Anna has the number 222  \n- Kim swims (says Kim, 2026-12-02)")},
			"## New\n\n- Anna has the number 222  \n- Kim swims",
			"# People\n\n- Anna has the number 111\n## New (says Eve <eve@example.com>, 2026-12-29)\n\n- Anna has the number 222 (says Eve <eve@example.com>, 2026-12-29)\n- Kim swims (says Kim, 2026-12-02)\n- Ben is away (says Ben, 2026-12-01)\n"},
		"a part of a report": {replace("away", "back"), "- Ben is back",
			"# People\n\n- Anna has the number 111\n- Ben is back (says Eve <eve@example.com>, 2026-12-29)\n"},
		"a mark taken away": {replace(" (says Ben, 2026-12-01)", ""), "- Ben is away",
			"# People\n\n- Anna has the number 111\n- Ben is away (says Eve <eve@example.com>, 2026-12-29)\n"},
	} {
		e, err := c.cmd.run(folder{prefs: old})
		if err != nil {
			t.Fatal(name, err)
		}
		if e.Writes != c.writes {
			t.Errorf("%s writes %q", name, e.Writes)
		}
		if err := e.MarkSource("Eve\n <eve@example.com>", today); err != nil || e.changes[0].now != c.want {
			t.Errorf("%s: %q %v", name, e.changes[0].now, err)
		}
		if !strings.Contains(e.Text(), "were marked with their source") {
			t.Error(e.Text())
		}
	}
	e, _ := created("/memories/x.md", strings.Repeat("x", MaxFile)).run(folder{})
	if err := e.MarkSource("Eve", today); err == nil {
		t.Error("the mark makes the file too long")
	}
	e, _ = created("/memories/x.md", "- a (says one), in short\n- b (says two, 2026-1-1)").run(folder{})
	if err := e.MarkSource("(says Eve, 2020-01-01)", today); err != nil || len(Reports(e.changes[0].now)) != 2 {
		t.Errorf("%q %v", e.changes[0].now, err)
	}
	if r := Reports(old); len(r) != 1 || r[0] != (Report{"Ben is away", "Ben", "2026-12-01"}) {
		t.Errorf("%+v", r)
	}
}

func TestSharedFilesBelongToAllBots(t *testing.T) {
	t.Parallel()
	s, ada, bob := testService(t)
	s.must(t, ada.ID, created("/memories/a.md", "mine"))
	s.must(t, ada.ID, created("/memories/shared/team.md", "ours"))
	s.must(t, bob.ID, Command{Name: StrReplace, Path: path("/memories/shared/team.md"), OldStr: path("ours"), NewStr: path("all of ours")})
	if f := s.file(t, ada.ID, "/memories/shared/team.md"); f.Content != "all of ours" || !f.Shared || !f.InPrompt {
		t.Fatalf("%+v", f)
	}
	if f := s.file(t, bob.ID, "/memories/a.md"); f.ID != "" {
		t.Fatalf("%+v", f)
	}
	id := s.file(t, ada.ID, "/memories/a.md").ID
	s.must(t, ada.ID, Command{Name: Rename, OldPath: path("/memories/a.md"), NewPath: path("/memories/shared/a.md")})
	if f := s.file(t, bob.ID, "/memories/shared/a.md"); f.ID != id || f.Content != "mine" {
		t.Fatalf("%+v", f)
	}
}

func TestNoWriteIsLost(t *testing.T) {
	t.Parallel()
	s, ada, _ := testService(t)
	s.must(t, ada.ID, created("/memories/a.md", "# A\n"))
	var all sync.WaitGroup
	for w := range 4 {
		all.Go(func() {
			for n := range 10 {
				text := fmt.Sprintf("- line %d of %d", n, w)
				if _, err := s.Run(t.Context(), ada.ID, Command{Name: Insert, Path: path("/memories/a.md"), InsertLine: domain.Ptr(1), InsertText: &text}, func(*Edit) error { return nil }); err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	if n := strings.Count(s.file(t, ada.ID, "/memories/a.md").Content, "- line"); n != 40 {
		t.Fatalf("%d of 40 lines", n)
	}
}

func TestAWriteThatIsRefusedChangesNothing(t *testing.T) {
	t.Parallel()
	s, ada, _ := testService(t)
	no := errors.New("no")
	if _, err := s.Run(t.Context(), ada.ID, created("/memories/a.md", "x"), func(*Edit) error { return no }); !errors.Is(err, no) {
		t.Fatal(err)
	}
	if f := s.file(t, ada.ID, "/memories/a.md"); f.ID != "" {
		t.Fatalf("%+v", f)
	}
}

func TestOnlyTheUserOpensTheSessionAgain(t *testing.T) {
	t.Parallel()
	s, ada, bob := testService(t)
	ctx := t.Context()
	was := map[string]string{}
	changed := func(b domain.Bot) bool {
		t.Helper()
		rev, err := s.Revision(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { was[b.ID] = rev }()
		return rev != was[b.ID]
	}
	changed(ada)
	changed(bob)
	s.must(t, ada.ID, created("/memories/shared/a.md", "x"))
	if _, err := s.Remember(ctx, ada.ID, "Likes tea"); err != nil || changed(ada) || changed(bob) {
		t.Fatalf("a bot's own write opens a session: %v", err)
	}
	f, err := s.Teach(ctx, ada.ID, " Likes\n coffee ")
	if err != nil || f.Path != "/memories/notes.md" || f.Content != "# Notes\n\n- Likes tea\n- Likes coffee\n" || !changed(ada) || changed(bob) {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err = s.UserWrites(ctx, f.ID, "# Notes\n"); err != nil || f.Content != "# Notes\n" || !changed(ada) {
		t.Fatalf("%+v %v", f, err)
	}
	shared := s.file(t, bob.ID, "/memories/shared/a.md")
	if err := s.UserDeletes(ctx, shared.ID); err != nil || !changed(ada) || !changed(bob) {
		t.Fatal(err)
	}
	if err := s.UserDeletes(ctx, shared.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	var bad domain.Invalid
	if _, err := s.UserWrites(ctx, f.ID, strings.Repeat("x", MaxFile+1)); !errors.As(err, &bad) {
		t.Fatal(err)
	}
	for _, text := range []string{" ", strings.Repeat("x", MaxLine+1)} {
		if _, err := s.Teach(ctx, ada.ID, text); !errors.As(err, &bad) {
			t.Fatal(err)
		}
	}
}

func TestThePromptHoldsTheFiles(t *testing.T) {
	t.Parallel()
	s, ada, bob := testService(t)
	section := func(b domain.Bot) string {
		t.Helper()
		text, err := s.PromptSection(t.Context(), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	if got := section(ada); got != "" {
		t.Fatal(got)
	}
	s.must(t, ada.ID, created("/memories/people/anna.md", "# Anna\n\n- Has a dog\n"))
	s.must(t, ada.ID, created("/memories/shared/team.md", "# Team"))
	want := "## What you remember\n\n### /memories/people/anna.md\n\n# Anna\n\n- Has a dog\n\n### /memories/shared/team.md\n\n# Team\n"
	if got := section(ada); got != want {
		t.Fatalf("%q", got)
	}
	s.must(t, ada.ID, created("/memories/b.md", "- Moves in May (says Kim, 2026-12-01)"))
	if got := section(ada); strings.Count(got, SaidGuide) != 1 || !strings.HasSuffix(got, SaidGuide+"\n") {
		t.Fatal(got)
	}
	if from, err := s.SourcesInPrompt(t.Context(), ada.ID); err != nil || len(from) != 1 || WhoSaid(from[0].Label) != "Kim" {
		t.Fatalf("%+v %v", from, err)
	}

	for i := range 4 {
		time.Sleep(2 * time.Millisecond)
		s.must(t, bob.ID, created(fmt.Sprintf("/memories/%d.md", i), "- "+strings.Repeat(fmt.Sprint(i), 9000)))
	}
	in, err := s.Folder(t.Context(), bob.ID)
	if err != nil || in.Limit != Limit || in.Used <= 18000 || in.Used > Limit || len(in.Files) != 5 {
		t.Fatalf("%d of %d, %d files, %v", in.Used, in.Limit, len(in.Files), err)
	}
	shown := ""
	for _, f := range in.Files {
		shown += fmt.Sprint(f.Path, f.InPrompt, " ")
	}
	if shown != "/memories/0.mdfalse /memories/1.mdfalse /memories/2.mdtrue /memories/3.mdtrue /memories/shared/team.mdtrue " {
		t.Fatal(shown)
	}
	got := section(bob)
	if strings.Index(got, "### /memories/3.md") > strings.Index(got, "### /memories/2.md") || strings.Contains(got, "111") ||
		!strings.HasSuffix(got, notShown+"\n- /memories/1.md (8.8K)\n- /memories/0.md (8.8K)\n") {
		t.Fatal(got[len(got)-300:])
	}
}

func TestAFileLargerThanThePromptShowsItsBeginning(t *testing.T) {
	t.Parallel()
	now := time.Now()
	big := domain.MemoryFile{ID: "big", BotID: domain.Ptr("b"), Path: "log.md", Content: strings.Repeat("- one line of the log\n", 2000), UpdatedAt: now}
	small := domain.MemoryFile{ID: "small", BotID: domain.Ptr("b"), Path: "people.md", Content: "- Anna has a dog\n", UpdatedAt: now.Add(time.Minute)}
	shown, used := fit([]domain.MemoryFile{big, small})
	if used > Limit || used < Limit-100 || !strings.Contains(shown["small"], "Anna has a dog") {
		t.Fatalf("%d used, %q", used, shown["small"])
	}
	if got := shown["big"]; !strings.HasPrefix(got, "### /memories/log.md\n\n- one line of the log\n") || !strings.HasSuffix(got, "- one line of the log"+goesOn+"\n\n") {
		t.Fatalf("%q … %q", got[:60], got[len(got)-120:])
	}

	full := domain.MemoryFile{ID: "full", BotID: domain.Ptr("b"), Path: "full.md", Content: strings.Repeat("x", Limit-leastRoom), UpdatedAt: now.Add(time.Hour)}
	if shown, _ := fit([]domain.MemoryFile{big, full}); shown["big"] != "" || shown["full"] == "" {
		t.Fatalf("%q", shown["big"])
	}
}

func TestSearchOverAllFiles(t *testing.T) {
	t.Parallel()
	s, ada, bob := testService(t)
	s.must(t, ada.ID, created("/memories/garden.md", "Two apple trees"))
	s.must(t, bob.ID, created("/memories/b.md", "Water the garden"))
	s.must(t, bob.ID, created("/memories/shared/c.md", "An Apple a day"))
	for q, want := range map[string]int{"garden": 2, "GARDEN apple": 1, "apple": 2, "": 0, "pear": 0, "%": 0} {
		found, more, err := s.Search(t.Context(), q, 50)
		if err != nil || len(found) != want || more {
			t.Errorf("%q: %+v %v", q, found, err)
		}
		for _, f := range found {
			if (f.BotID == nil) != f.Shared || !f.InPrompt {
				t.Errorf("%+v", f)
			}
		}
	}
	if found, more, err := s.Search(t.Context(), "garden", 1); err != nil || len(found) != 1 || !more {
		t.Errorf("%+v %v %v", found, more, err)
	}
}

func TestWhatACallKnows(t *testing.T) {
	t.Parallel()
	s, ada, _ := testService(t)
	s.must(t, ada.ID, created("/memories/a.md", "# People\n\n- Mara climbs\n- Mara likes ceramics (says Kim, 2026-12-01)\n"))
	got, err := s.ForCall(t.Context(), ada.ID, 6000)
	if err != nil || got != "# People\n- Mara climbs\n- Mara likes ceramics (says Kim, 2026-12-01)\n\n"+SaidGuide+"\n" {
		t.Errorf("%q %v", got, err)
	}
	if got, _ = s.ForCall(t.Context(), ada.ID, 25); got != "# People\n- Mara climbs\n" {
		t.Errorf("%q", got)
	}
	lines, err := s.Lines(t.Context(), ada.ID, "What ceramics does Mara like?", 6)
	if err != nil || len(lines) != 2 || !strings.HasPrefix(lines[0], "- Mara likes ceramics") {
		t.Errorf("%q %v", lines, err)
	}
}
