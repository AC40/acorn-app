package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
)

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

func TestEveryTextOfTheDatabaseIsWipedOrLeftOnPurpose(t *testing.T) {
	s := openTest(t)
	left := map[string]string{
		"memories":        "kind source",
		"work_items":      "owner state claim_state changed_by",
		"told":            "state reason feedback",
		"lessons":         "kind",
		"tasks":           "kind brain started_by report state stopped_by origin",
		"routine_reports": "",
		"routine_runs":    "status trigger_type detail reason",
		"outside_marks":   "session kind",
		"items":           "kind status author data reactions",
		"settings":        "key",
	}
	tablesLeft := strings.Fields(`apple_devices apple_grants approval_requests approval_rules auto_decisions bots chiefs
		collection_changes collection_rows collections connections devices event_accounts forgotten groups instruction_versions
		mail_accounts mail_outbox mail_senders meeting_segments meetings notifications page_action_confirms page_action_runs
		page_versions pages pairing_codes providers routine_triggers routines rule_suggestions runtime_sessions secrets side_chats
		threads turns uploads usage_records`)
	wiped := map[string]bool{}
	for _, c := range wipeColumns {
		wiped[c.table+"."+c.column] = true
	}
	texts, err := list(t.Context(), s.db, scanText, `SELECT m.name || '.' || c.name FROM sqlite_schema m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND m.name NOT LIKE '%\_fts%' ESCAPE '\' AND c.type = 'TEXT' AND c.name <> 'id' AND c.name NOT LIKE '%\_id' ESCAPE '\'`)
	if err != nil || len(texts) < 100 {
		t.Fatalf("%d columns, %v", len(texts), err)
	}
	for _, name := range texts {
		table, column, _ := strings.Cut(name, ".")
		onPurpose := slices.Contains(tablesLeft, table) || slices.Contains(strings.Fields(left[table]), column)
		if wiped[name] == onPurpose {
			t.Errorf("%s: wiped %v, left on purpose %v; a word that a bot was told to forget must not stay where the bot reads it again", name, wiped[name], onPurpose)
		}
	}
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
	must(s.CreateMemory(ctx, domain.Memory{ID: "m1", BotID: &b.ID, Content: w, SaidBy: w, Past: domain.Past{{Until: w, SaidBy: w, Text: w}, {Text: `"` + w + `" & <more>`}}, CreatedAt: now, UpdatedAt: now}))
	must(s.CreateMemory(ctx, domain.Memory{ID: "m2", Content: w, CreatedAt: now, UpdatedAt: now}))
	must(s.DeleteMemory(ctx, "m2"))
	must(s.PutWork(ctx, domain.WorkItem{ID: "w", BotID: b.ID, What: w, Who: w, Note: w, Closed: w, Claim: w, State: domain.WorkOpen,
		Source: domain.WorkSource{By: domain.WorkByOthers, Senders: []string{"a@b.test", w}}, ClaimFrom: domain.WorkSource{By: domain.WorkByOthers, UntrustedLabel: w}, CreatedAt: now, UpdatedAt: now}))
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
	must(s.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(b.ID), BotID: b.ID, Kind: "mail", Senders: []string{w}, At: now}))
	must(s.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(b.ID), BotID: b.ID, Kind: "mail", Senders: []string{strings.ReplaceAll(w, "5093", "[forgotten]")}, At: now}))
	must(s.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(b.ID), BotID: b.ID, Kind: "other", UntrustedLabel: w, At: now}))
	must(s.SetSetting(ctx, "beside_news:"+b.ID, w))

	if before := textsWith(t, s, "5093"); len(before) != 25 {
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
