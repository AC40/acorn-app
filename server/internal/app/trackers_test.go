package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/pages"
)

func TestATrackerBecomesAFile(t *testing.T) {
	t.Parallel()
	a, b := appWithBot(t)
	ctx := t.Context()
	p, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Deals", Content: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO collections (id, page_id, name, title, columns, rev, created_at, updated_at) VALUES ('c', ?1, 'open', 'Open deals',
			'[{"id":"n","name":"Name","type":"text"},{"id":"v","name":"Value","type":"number"},{"id":"x","name":"Old","type":"text","deleted":true},
			  {"id":"s","name":"Stage","type":"choice","options":[{"id":"o1","name":"Won","color":"green"}]},{"id":"d","name":"Done","type":"checkbox"}]', 1, 1, 1)`,
		`INSERT INTO collection_rows (collection_id, id, version, cells, cell_versions, position, created_at, updated_at, updated_by, deleted_rev) VALUES
			('c', 'r1', 1, '{"n":"Globex, Inc.","v":2.5,"x":"no","d":true}', '{}', 2, 1, 1, '{"type":"user"}', NULL),
			('c', 'r2', 1, '{"n":"ACME","v":1000000,"s":"o1"}', '{}', 1, 1, 1, '{"type":"user"}', NULL),
			('c', 'r3', 1, '{"n":"Gone"}', '{}', 3, 1, 1, '{"type":"user"}', 1)`,
	} {
		if _, err := a.Store.DB().ExecContext(ctx, q, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(a.Files.HomeDir(b.Handle), trackerDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deals-open.csv"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.exportTrackers(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const want = "Name,Value,Stage,Done\nACME,1000000,Won,\n\"Globex, Inc.\",2.5,,yes\n"
	if got, err := os.ReadFile(filepath.Join(dir, "deals-open-2.csv")); err != nil || string(got) != want {
		t.Errorf("%q %v", got, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "deals-open.csv")); string(got) != "mine" {
		t.Errorf("a file of the bot was replaced by %q", got)
	}
	if all, _ := os.ReadDir(dir); len(all) != 2 {
		t.Errorf("%d files", len(all))
	}
	notes, err := a.Store.Notifications(ctx, 10)
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0].Body, "“Open deals” is now trackers/deals-open-2.csv") {
		t.Errorf("%+v %v", notes, err)
	}
}
