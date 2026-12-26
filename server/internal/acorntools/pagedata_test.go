package acorntools_test

import (
	"fmt"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/pages"
)

func TestDataTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Tracker", domain.BotPermissions{})
	o := mkBot(t, a, ctx, "Other", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	run := func(bot, name string, args map[string]any, wantErr bool, want ...string) string {
		t.Helper()
		r := call(t, ctx, find(ts, name), bot, args)
		got := text(r)
		if r.IsError != wantErr {
			t.Fatalf("%s: error %v: %s", name, r.IsError, got)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Fatalf("%s: no %q in: %s", name, w, got)
			}
		}
		return got
	}
	table := map[string]any{"page": "deals", "name": "deals", "columns": []any{map[string]any{"name": "Name"},
		map[string]any{"name": "Stage", "type": "choice", "options": []any{"Open", "Won"}}, map[string]any{"name": "Value", "type": "number", "unit": "€"}},
		"rows": []any{map[string]any{"Name": "ACME", "Stage": "Open", "Value": 10}}}
	run(b.ID, "data_create", table, true, "no page named")
	// A page that shows data that is not there yet: the bot is told.
	run(b.ID, "page_write", map[string]any{"name": "deals", "title": "Deals", "content": "```acorn\nview: board\ndata: deals\ngroup: Stage\n```"}, false, "line 1", "data_create makes it")
	run(b.ID, "data_create", table, false, `Made "deals"`, "Open | Won", "Row ids: r")
	run(b.ID, "page_write", map[string]any{"name": "deals", "title": "Deals", "content": "```acorn\nview: board\ndata: deals\ngroup: Value\n```"}, false, "number column")
	run(b.ID, "data_add", map[string]any{"page": "deals", "rows": []any{map[string]any{"Name": "Globex", "Stage": "Maybe"}}}, true, "the choices are Open, Won (data_columns can add one)")
	run(b.ID, "data_add", map[string]any{"page": "deals", "rows": []any{map[string]any{"Name": "Globex", "Stage": "Won"}}}, false, "2 rows")

	pg, _ := a.Store.PageByName(ctx, b.ID, "deals")
	_, rows, _ := a.Store.CollectionRows(ctx, pg.ID, "deals")
	id := rows[0].ID
	// The user edits; the bot is told when it reads, and cannot overwrite it blindly.
	if _, err := a.Pages.UpdateRows(ctx, pg.ID, "deals", []pages.RowEdit{{ID: id, Cells: map[string]any{"Value": 99.0}}}, pages.UserActor("")); err != nil {
		t.Fatal(err)
	}
	run(b.ID, "data_update", map[string]any{"page": "deals", "rows": []any{map[string]any{"id": id, "version": 1, "set": map[string]any{"Value": 5}}}}, true, `The user changed Value of "ACME" to "99"`, "version 2")
	run(b.ID, "data_query", map[string]any{"page": "deals", "where": []any{"Value > 50"}}, false, "user made 1 change", `"version":2,"Name":"ACME","Stage":"Open","Value":99}`, "1 row matches")
	run(b.ID, "data_changes", map[string]any{"page": "deals", "by": "user"}, false, "the user · Set Value of “ACME” to 99", `"10" → "99"`)
	run(b.ID, "data_update", map[string]any{"page": "deals", "rows": []any{map[string]any{"id": id, "version": 2, "set": map[string]any{"Stage": "won"}}}}, false, "to Won")
	run(b.ID, "data_query", map[string]any{"page": "deals", "group_by": "Stage", "sum": "Value"}, false, "- Won: 2, sum 99")
	run(b.ID, "page_update", map[string]any{"name": "deals", "edits": []any{map[string]any{"find": "group: Value", "replace": "group: Stage"}}}, false)
	run(b.ID, "data_columns", map[string]any{"page": "deals", "delete": []any{"Stage"}}, false, "To fix on the page", "was deleted")
	run(b.ID, "data_columns", map[string]any{"page": "deals", "restore": []any{"Stage"}, "change": []any{map[string]any{"column": "Stage", "add_options": []any{"Lost"}}}}, false, "Open | Won | Lost")

	// Another bot has no way to this data.
	for name, args := range map[string]map[string]any{"data_query": {"page": "deals"}, "data_add": {"page": "deals", "rows": []any{map[string]any{}}}, "data_delete": {"page": "deals", "whole_table": true}} {
		run(o.ID, name, args, true, "no page named")
	}

	del := run(b.ID, "data_delete", map[string]any{"page": "deals", "whole_table": true}, false, "data_undo with change ")
	run(b.ID, "data_query", map[string]any{"page": "deals", "data": "deals"}, true, "was deleted")
	change := strings.Fields(del[strings.Index(del, "with change ")+len("with change "):])[0]
	run(o.ID, "data_undo", map[string]any{"page": "deals", "change": change}, true)
	run(b.ID, "data_undo", map[string]any{"page": "deals", "change": change}, false, "Undid")

	// Results stay small, with paging.
	var many []any
	for i := range 300 {
		many = append(many, map[string]any{"Name": fmt.Sprint("Deal ", i, strings.Repeat(" long", 40))})
	}
	run(b.ID, "data_add", map[string]any{"page": "deals", "rows": many}, false, "302 rows")
	got := run(b.ID, "data_query", map[string]any{"page": "deals", "limit": 5000}, false, "of 302. Read on with offset")
	if len(got) > 26<<10 {
		t.Fatalf("result of %d bytes", len(got))
	}
}
