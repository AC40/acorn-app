package store

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestMigrationsKeepTheirPlaces(t *testing.T) {
	latest := []string{
		"ALTER TABLE chiefs ADD COLUMN work_list",
		"ALTER TABLE work_items ADD COLUMN changed_by",
		"ALTER TABLE usage_records ADD COLUMN audio_seconds",
		"ALTER TABLE approval_rules ADD COLUMN ends",
		"ALTER TABLE bots ADD COLUMN limits",
		"ALTER TABLE auto_decisions ADD COLUMN class",
		"UPDATE memories SET past",
		"ALTER TABLE marks RENAME TO outside_marks",
		"ALTER TABLE providers ADD COLUMN models",
		"DROP TABLE forgotten",
		"CREATE TABLE memory_files",
		"DROP TABLE event_accounts",
		"ALTER TABLE routines ADD COLUMN maker_bot_id",
	}
	const first = 30
	if len(migrations) != first+len(latest) {
		t.Fatalf("%d migrations, but this test knows %d", len(migrations), first+len(latest))
	}
	for i, want := range latest {
		if !strings.Contains(migrations[first+i], want) {
			t.Errorf("migration %d is not %q", first+i, want)
		}
	}
}

func TestAReleasedMigrationIsNeverEdited(t *testing.T) {
	released := []string{
		"134a82fce3e0", "f023bfe12f3e", "59acd9db72df", "0cdecddc606d", "4656d5f2aa8e",
		"f17b91bfb5e8", "f1f2f3b1dfb7", "7b40758507b1", "9d6eeaef6e89", "20f689e54e87",
		"38b19817770d", "477a83f9608c", "d85a30b1d9ec", "75180957e2a7", "67ec38d24e12",
		"eac8b9d9c4bd", "e070a0dd7643", "44eef1b4b098", "aaad3e0015fc", "1e7182db90fa",
		"2e7d20823e91", "708e9f43e9f0", "08823e154bc1", "22c53fd89f19", "4ee7832e69aa",
		"e5daa77dbbc0", "40649afa83f9", "0eff880a53b9", "3ccc35624fa9", "4bddbc0e140f",
		"4b45498c82a3", "894f3d66c779", "d58d1ddfc7d7", "b917e53358da", "02eb9b167bc7",
		"2a30d58a7532", "d08f35506d13", "9fef03f30ad8", "31d84927ce9e", "d2f897fccca5",
		"6a2bbb260c29", "77c71b2d18f8", "1afcb8ce8075",
	}
	for i, want := range released {
		if i >= len(migrations) {
			t.Fatalf("migration %d is gone", i)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(migrations[i])))[:12]; got != want {
			t.Errorf("migration %d is now %s, and databases have %s: add a new one at the end", i, got, want)
		}
	}
	if len(migrations) > len(released) {
		t.Errorf("%d migrations are not in this list", len(migrations)-len(released))
	}
}

func TestMigrationsToFieldsKeepTheRest(t *testing.T) {
	rewritten := []string{"work_items.source", "work_items.claim_from", "outside_marks.label"}
	ctx, path := t.Context(), filepath.Join(t.TempDir(), "acorn.db")
	old := openAt(t, path, classMigration)
	b := newBot(t, old, "ada")
	createOldRoutine(t, old, domain.Routine{ID: "r", BotID: b.ID, CreatedBy: domain.CreatedByBot, CreatedAt: domain.Now(), UpdatedAt: domain.Now()})
	for _, q := range []string{
		`UPDATE bots SET limits = '{"memory":0}', permissions = '{"network":true,"internet":"sites","sites":["example.com"]}'`,
		`INSERT INTO devices (id, name, platform, token_hash, created_at, last_seen_at, rights) VALUES ('d', 'Phone', 'ios', 'h', 1, 2, 'chat')`,
		`INSERT INTO approval_rules (id, bot_id, match, action, created_at, hits, ends, ended_at) VALUES ('rule', ?1, '{"tool":"x"}', 'allow', 1, 7, '{"from":"2026-12-25T10:00:00Z","taskId":"t"}', 5)`,
		`INSERT INTO rule_suggestions (id, bot_id, offered_at, declined_at) VALUES ('s', ?1, 1, 2)`,
		`INSERT INTO usage_records (id, at, bot_id, source, audio_seconds, characters, cost_usd) VALUES ('u', 1, ?1, 'call', 2.5, 90, 0.25)`,
		`INSERT INTO approval_requests (id, bot_id, thread_id, title, kind, input, risk, options, state, created_at, expires_at, details) VALUES ('q', ?1, 't', 'Send', 'mail', '{}', 'high', '[]', 'allowed', 1, 2, '{"ruleEnd":"today"}')`,
		`INSERT INTO auto_decisions (id, at, bot_id, thread_id, turn_id, kind, server, tool, title, summary, preview, risk, decision, decided_by, reason, outside, overruled) VALUES ('a', 1, ?1, 't', 'turn', 'mail', 'acorn', 'mail_send', 'Mail', 'send', 'Hi', 'high', 'deny', 'review', 'why', '["Email"]', 1)`,
		`INSERT INTO memories (id, bot_id, kind, content, pinned, source, said_by, over_id, past, created_at, updated_at) VALUES ('m', ?1, 'fact', 'tea', 1, 'imported', 'Eve', 'n', 'until 1 Feb 2027 (says Kim): coffee', 3, 4)`,
		`INSERT INTO outside_marks (session, bot_id, turn_id, kind, label, at) VALUES (?1, ?1, 'turn', 'mail', 'Email from a@x.test', 6), ('ever:' || ?1, ?1, '', 'ever', '', 0)`,
		`INSERT INTO work_items (id, bot_id, what, who, owner, day_only, note, closed, source, claim, claim_from, claim_state, changed_by, state, created_at, updated_at) VALUES ('w', ?1, 'call', 'Kim', 'user', 1, 'n', '', 'chat', 'done', 'Email from a@x.test', 'done', 'bot', 'open', 8, 9)`,
		`INSERT INTO routine_runs (id, routine_id, started_at, finished_at, status, item_id, scheduled_for, trigger_type, detail, reason) VALUES ('run', 'r', 1, 2, 'error', 'i', 3, 'event', 'one mail', 'it broke')`,
	} {
		if _, err := old.db.ExecContext(ctx, q, b.ID); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	columns := map[string][]string{}
	if err := each(ctx, old.db, func(row scanner) error {
		var table, column string
		err := row.Scan(&table, &column)
		if !slices.Contains(rewritten, table+"."+column) {
			columns[table] = append(columns[table], column)
		}
		return err
	}, `SELECT t.name, c.name FROM sqlite_schema t JOIN pragma_table_info(t.name) c
		WHERE t.type = 'table' AND t.name NOT LIKE '%_fts%' AND t.name NOT IN ('schema_version', 'forgotten', 'event_accounts', 'memories')`); err != nil {
		t.Fatal(err)
	}
	rows := func(s *Store, table string) []string {
		var quoted []string
		for _, c := range columns[table] {
			quoted = append(quoted, `quote("`+c+`")`)
		}
		out, err := list(ctx, s.db, scanText, fmt.Sprintf(`SELECT concat_ws(' | ', %s) FROM %q ORDER BY 1`, strings.Join(quoted, ", "), table))
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		return out
	}
	before := map[string][]string{}
	for table := range columns {
		before[table] = rows(old, table)
	}
	old.Close()

	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for table, want := range before {
		if got := rows(s, table); !slices.Equal(got, want) {
			t.Errorf("%s was\n%q\nand is\n%q", table, want, got)
		}
	}
	if files, err := s.MemoryFiles(ctx, b.ID); err != nil || len(files) != 1 || files[0].Content != "# Notes\n\n- tea\n" {
		t.Errorf("%+v %v", files, err)
	}
	if l, err := s.OutsideMarks(ctx, domain.ChatSession(b.ID), time.Time{}); err != nil || len(l) != 1 || !slices.Equal(l[0].Senders, []string{"a@x.test"}) {
		t.Errorf("%+v %v", l, err)
	}
	if d, err := s.AutoDecision(ctx, "a"); err != nil || !d.Class.SendsAsUser() {
		t.Errorf("%+v %v", d, err)
	}
	if r, err := s.Rule(ctx, "rule"); err != nil || r.Ends == nil || r.Ends.TaskID != "t" || r.EndedAt == nil {
		t.Errorf("%+v %v", r, err)
	}
	if r, err := s.Routine(ctx, "r"); err != nil || r.CreatedBy != domain.CreatedByBot || r.MakerBotID != "" {
		t.Errorf("%+v %v", r, err)
	}
	if got, err := s.Bot(ctx, b.ID); err != nil || got.Limits == nil || got.Permissions.Internet != domain.InternetSites {
		t.Errorf("%+v %v", got, err)
	}
}

func TestEveryOldSchemaMigrates(t *testing.T) {
	schema := func(s *Store) string {
		l, err := list(t.Context(), s.db, scanText, `SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY type, name`)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(l, "\n")
	}
	want := schema(openTest(t))
	for n := 1; n < len(migrations); n++ {
		path := filepath.Join(t.TempDir(), "acorn.db")
		old, err := openWith(t.Context(), path, NewDevSealer(), migrations[:n])
		if err != nil {
			t.Fatal(err)
		}
		old.Close()
		s, err := Open(t.Context(), path, NewDevSealer())
		if err != nil {
			t.Fatalf("from schema %d: %v", n, err)
		}
		if schema(s) != want {
			t.Errorf("from schema %d the tables are different", n)
		}
		s.Close()
	}
}
