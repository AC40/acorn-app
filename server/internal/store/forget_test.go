package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
)

// textsWith returns every table.column that still holds a word, also in rows
// that nobody lists. The search tables are left out: their rows follow the
// ones they index.
func textsWith(t *testing.T, s *Store, word string) []string {
	t.Helper()
	ctx := context.Background()
	columns, err := s.db.QueryContext(ctx, `SELECT m.name, c.name FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type = 'table' AND m.name NOT LIKE '%\_fts%' ESCAPE '\'`)
	if err != nil {
		t.Fatal(err)
	}
	var all [][2]string
	for columns.Next() {
		var c [2]string
		if err := columns.Scan(&c[0], &c[1]); err != nil {
			t.Fatal(err)
		}
		all = append(all, c)
	}
	if err := columns.Err(); err != nil || len(all) < 100 {
		t.Fatalf("%d columns, %v", len(all), err)
	}
	var out []string
	for _, c := range all {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM "`+c[0]+`" WHERE instr("`+c[1]+`", ?) > 0`, word).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			out = append(out, c[0]+"."+c[1])
		}
	}
	return out
}

func TestWipeReachesAllThatABotReadsAgain(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b, other := newBot(t, s, "ada"), newBot(t, s, "bob")
	now := domain.Now()
	const w = "the code 5093"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreateMemory(ctx, domain.Memory{ID: "m1", BotID: &b.ID, Content: w, Past: domain.Past{{Until: w, SaidBy: w, Text: w}, {Text: `"` + w + `" & <more>`}}, CreatedAt: now, UpdatedAt: now}))
	must(s.CreateMemory(ctx, domain.Memory{ID: "m2", Content: w, CreatedAt: now, UpdatedAt: now}))
	must(s.DeleteMemory(ctx, "m2"))
	must(s.PutWork(ctx, domain.WorkItem{ID: "w", BotID: b.ID, What: w, Who: w, Note: w, Closed: w, Claim: w, State: domain.WorkOpen,
		Source: domain.WorkSource{By: domain.WorkByOthers, Senders: []string{"a@b.test", w}}, ClaimFrom: domain.WorkSource{By: domain.WorkByOthers, Label: w}, CreatedAt: now, UpdatedAt: now}))
	must(s.PutTold(ctx, domain.Told{ID: "t", BotID: b.ID, Title: w, Text: w, WhyNow: w, At: now}))
	must(s.AddLesson(ctx, domain.Lesson{ID: "l", BotID: b.ID, Text: w, CreatedAt: now}))
	for id, owner := range map[string][2]string{"own": {b.ID, b.ID}, "asked": {b.ID, other.ID}, "helped": {other.ID, b.ID}} {
		must(s.CreateTasks(ctx, []domain.Task{{ID: id, OwnerID: owner[0], WorkerID: owner[1], ThreadID: "thread-" + id, Title: w, Prompt: w,
			Result: domain.Ptr(w), Error: domain.Ptr(w), Activity: w, CreatedAt: now, UpdatedAt: now}}))
	}
	must(s.CreateRoutine(ctx, domain.Routine{ID: "r", BotID: b.ID, Name: "Doors", CreatedAt: now, UpdatedAt: now}))
	must(s.AddRoutineReport(ctx, domain.RoutineReport{ID: "rr", RoutineID: "r", Text: w, CreatedAt: now}))
	must(s.CreateItem(ctx, &domain.Item{ThreadID: b.ThreadID, Kind: domain.KindCompaction, Text: domain.Ptr(w), Status: domain.ItemDone}))
	must(s.CreateRoutineRun(ctx, domain.RoutineRun{ID: "run", RoutineID: "r", Status: "failed", Senders: []string{w}, StartedAt: now}))
	// These two are the same without the word.
	must(s.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(b.ID), BotID: b.ID, Kind: "mail", Senders: []string{w}, At: now}))
	must(s.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(b.ID), BotID: b.ID, Kind: "mail", Senders: []string{strings.ReplaceAll(w, "5093", "[forgotten]")}, At: now}))
	must(s.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(b.ID), BotID: b.ID, Kind: "other", Label: w, At: now}))
	must(s.SetSetting(ctx, "beside_news:"+b.ID, w))

	if before := textsWith(t, s, "5093"); len(before) != 24 {
		t.Fatalf("the word is in %d columns: %v", len(before), before)
	}
	changed, err := s.Wipe(ctx, b.ID, func(s string) (string, bool) {
		return strings.ReplaceAll(s, "5093", "[forgotten]"), strings.Contains(s, "5093")
	})
	if err != nil {
		t.Fatal(err)
	}
	if left := textsWith(t, s, "5093"); len(left) != 0 {
		t.Fatalf("the word is still in %v", left)
	}
	slices.Sort(changed["task"])
	if !slices.Equal(changed["task"], []string{"asked", "helped", "own"}) || !slices.Equal(changed["report"], []string{"rr"}) || len(changed["memory"]) != 2 {
		t.Fatalf("%v", changed)
	}
}

func TestWipeLeavesOtherBotsAlone(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b, other := newBot(t, s, "ada"), newBot(t, s, "bob")
	now := domain.Now()
	if err := s.CreateMemory(ctx, domain.Memory{ID: "m", BotID: &other.ID, Content: "5093", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRoutine(ctx, domain.Routine{ID: "r", BotID: other.ID, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRoutineReport(ctx, domain.RoutineReport{ID: "rr", RoutineID: "r", Text: "5093", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	changed, err := s.Wipe(ctx, b.ID, func(string) (string, bool) { return "", true })
	if err != nil || len(changed) != 0 {
		t.Fatalf("%v %v", changed, err)
	}
}
