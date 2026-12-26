package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/pages"
	"acorn/internal/store"
	"acorn/internal/threads"
)

var user = pages.UserActor("")

func botActor(b domain.Bot) pages.Actor { return pages.Actor{Author: threads.BotAuthor(b)} }

func deals(t *testing.T, a *app.App, ctx context.Context, b domain.Bot) (domain.Page, domain.PageDataEvent) {
	t.Helper()
	p, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Deals", Content: "# Deals\n\n```acorn\nview: board\ndata: deals\ngroup: Stage\n```\n"})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := a.Pages.CreateCollection(ctx, p, pages.NewCollection{Name: "deals", Columns: []pages.ColumnInput{
		{Name: "Name"}, {Name: "Stage", Type: "choice", Options: []domain.OptionInput{{Name: "Open"}, {Name: "Won"}, {Name: "Lost"}}},
		{Name: "Value", Type: "number", Unit: "€"}, {Name: "Due", Type: "date"}, {Name: "Signed", Type: "checkbox"},
		{Name: "Owner", Type: "person"}, {Name: "Site", Type: "link"},
	}, Rows: []map[string]any{
		{"Name": "ACME", "Stage": "open", "Value": 1200.0, "Due": "2026-12-24"},
		{"Name": "Globex", "Stage": "Won", "Value": "300", "Signed": true, "Owner": "Mia", "Site": "globex.com"},
		{"Name": "Initech", "Stage": "Open", "Due": "2026-12-22T15:30"},
	}}, botActor(b))
	if err != nil {
		t.Fatal(err)
	}
	return p, ev
}

func rows(t *testing.T, a *app.App, ctx context.Context, p domain.Page, q pages.Query) []domain.CollectionRow {
	t.Helper()
	r, err := a.Pages.QueryRows(ctx, p.ID, "deals", q)
	if err != nil {
		t.Fatal(err)
	}
	return r.Rows
}

func cell(t *testing.T, a *app.App, ctx context.Context, p domain.Page, rowID, column string) any {
	t.Helper()
	c, rs, err := a.Store.CollectionRows(ctx, p.ID, "deals")
	if err != nil {
		t.Fatal(err)
	}
	col, err := pages.FindColumn(c.Columns, column)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.ID == rowID {
			return pages.CellForBot(col, r.Cells[col.ID])
		}
	}
	t.Fatalf("row %s is gone", rowID)
	return nil
}

func TestCollectionBadInput(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	id := ev.Rows[0].ID
	for _, tc := range []struct {
		col  string
		v    any
		want string
	}{
		{"Value", "a lot", "needs a number"}, {"Value", true, "needs a number"}, {"Value", "NaN", "needs a number"}, {"Value", "Inf", "needs a number"},
		{"Due", "tomorrow", "needs a date"}, {"Due", "2026-02-30", "needs a date"}, {"Due", 5.0, "needs a date"},
		{"Stage", "Maybe", "the choices are Open, Won, Lost"}, {"Signed", "perhaps", "true or false"},
		{"Site", "javascript:alert(1)", "web address"}, {"Site", "file:///etc/passwd", "web address"}, {"Site", "https://", "web address"},
		{"Name", map[string]any{"a": 1.0}, "give text"}, {"Name", []any{"x"}, "give text"}, {"Name", strings.Repeat("x", pages.MaxCell+1), "longer than"},
		{"Name", "a\x00b", "not valid text"}, {"Nope", "x", "The columns are: Name, Stage"},
	} {
		_, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: id, Cells: map[string]any{tc.col: tc.v}}}, user)
		if !refused(err) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s=%.40v: %v", tc.col, tc.v, err)
		}
	}
	// One bad row: none is added.
	_, err := a.Pages.AddRows(ctx, p.ID, "deals", []pages.AddRow{{Cells: map[string]any{"Name": "ok"}}, {Cells: map[string]any{"Value": "x"}}}, user)
	if err == nil || !strings.Contains(err.Error(), "row 2") {
		t.Errorf("bad row: %v", err)
	}
	if n := len(rows(t, a, ctx, p, pages.Query{})); n != 3 {
		t.Errorf("%d rows after a refused add", n)
	}
	if _, err := a.Pages.AddRows(ctx, p.ID, "nope", []pages.AddRow{{}}, user); !errors.Is(err, pages.ErrNoData) || !strings.Contains(err.Error(), "deals") {
		t.Errorf("unknown data: %v", err)
	}
	for _, in := range []pages.NewCollection{
		{Name: "Bad Name", Columns: []pages.ColumnInput{{Name: "A"}}}, {Name: "x"}, {Name: "deals", Columns: []pages.ColumnInput{{Name: "A"}}},
		{Name: "x", Columns: []pages.ColumnInput{{Name: "A"}, {Name: "a"}}}, {Name: "x", Columns: []pages.ColumnInput{{Name: "A", Type: "money"}}},
		{Name: "x", Columns: []pages.ColumnInput{{Name: "id"}}},
	} {
		if _, err := a.Pages.CreateCollection(ctx, p, in, user); !refused(err) {
			t.Errorf("%+v accepted: %v", in, err)
		}
	}
	// Good values are stored in one form.
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: id, Cells: map[string]any{
		"Site": "me@acme.com", "Value": " 12.5 ", "Signed": "yes", "Owner": " Ada  L "}}}, user); err != nil {
		t.Fatal(err)
	}
	for col, want := range map[string]any{"Site": "mailto:me@acme.com", "Value": 12.5, "Signed": true, "Owner": "Ada L"} {
		if got := cell(t, a, ctx, p, id, col); got != want {
			t.Errorf("%s: %v", col, got)
		}
	}
}

func TestEditsDoNotGetLost(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	id := ev.Rows[0].ID
	bot := botActor(b)
	set := func(by pages.Actor, v int, cells map[string]any) error {
		_, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: id, Version: v, Cells: cells}}, by)
		return err
	}
	// Both start from version 1. Different cells: both edits stay.
	if err := set(user, 1, map[string]any{"Value": 1500.0}); err != nil {
		t.Fatal(err)
	}
	if err := set(bot, 1, map[string]any{"Stage": "Won"}); err != nil {
		t.Fatal(err)
	}
	// The same cell: the second one is told and changes nothing, not even its other cells.
	err := set(bot, 1, map[string]any{"Value": 900.0, "Owner": "Bot"})
	var c *pages.Conflict
	if !errors.As(err, &c) || c.Current != "1500" || c.Yours != "900" || c.Column != "Value" || c.Version != 3 || c.By.Type != domain.AuthorUser {
		t.Fatalf("conflict %+v (%v)", c, err)
	}
	if cell(t, a, ctx, p, id, "Value") != 1500.0 || cell(t, a, ctx, p, id, "Owner") != nil || cell(t, a, ctx, p, id, "Stage") != "Won" {
		t.Fatal("a refused edit changed something")
	}
	// The same value twice is no conflict; with the current version it goes through.
	if err := set(bot, 1, map[string]any{"Value": 1500.0}); err != nil {
		t.Fatal(err)
	}
	if err := set(bot, 3, map[string]any{"Value": 900.0}); err != nil {
		t.Fatal(err)
	}

	// Many writers at once, each its own row and cell.
	add := make([]pages.AddRow, 20)
	for i := range add {
		add[i].Cells = map[string]any{"Name": fmt.Sprint("n", i)}
	}
	res, err := a.Pages.AddRows(ctx, p.ID, "deals", add, user)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		for k, col := range []string{"Value", "Owner"} {
			wg.Go(func() {
				by := []pages.Actor{user, bot}[k]
				if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: res.Rows[i].ID, Version: 1, Cells: map[string]any{col: fmt.Sprint(i)}}}, by); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	for i, r := range res.Rows {
		if cell(t, a, ctx, p, r.ID, "Value") != float64(i) || cell(t, a, ctx, p, r.ID, "Owner") != fmt.Sprint(i) {
			t.Fatalf("row %d lost an edit", i)
		}
	}
	// A deleted row says so.
	if _, err := a.Pages.DeleteRows(ctx, p.ID, "deals", []string{id}, bot); err != nil {
		t.Fatal(err)
	}
	if err := set(user, 1, map[string]any{"Name": "x"}); !errors.Is(err, pages.ErrRowGone) {
		t.Fatalf("edit of a deleted row: %v", err)
	}
}

func TestUndo(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	id := ev.Rows[0].ID
	edit := func(by pages.Actor, cells map[string]any) domain.PageDataEvent {
		t.Helper()
		ev, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: id, Cells: cells}}, by)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	both := edit(user, map[string]any{"Value": 1.0, "Owner": "Ada"})
	edit(botActor(b), map[string]any{"Value": 2.0})
	// The bot changed one of the two cells since: only the other goes back.
	un, kept, err := a.Pages.Undo(ctx, p.ID, "deals", "", user)
	if err != nil || kept != 1 || domain.Deref(un.Change.UndoOf) != both.Change.ID {
		t.Fatalf("undo %+v kept %d: %v", un.Change, kept, err)
	}
	if cell(t, a, ctx, p, id, "Value") != 2.0 || cell(t, a, ctx, p, id, "Owner") != nil {
		t.Fatal("undo went wrong")
	}
	if _, _, err := a.Pages.Undo(ctx, p.ID, "deals", both.Change.ID, user); err == nil {
		t.Fatal("undone twice")
	}
	if _, _, err := a.Pages.Undo(ctx, p.ID, "deals", "", user); err == nil {
		t.Fatal("undo took a change of the bot")
	}
	// Redo is the undo of the undo.
	if _, _, err := a.Pages.Undo(ctx, p.ID, "deals", un.Change.ID, user); err != nil || cell(t, a, ctx, p, id, "Owner") != "Ada" {
		t.Fatalf("redo: %v", err)
	}
	// Deleted rows come back in their place with all cells.
	before := rows(t, a, ctx, p, pages.Query{})
	if _, err := a.Pages.DeleteRows(ctx, p.ID, "deals", []string{id, ev.Rows[2].ID}, user); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Pages.Undo(ctx, p.ID, "deals", "", user); err != nil {
		t.Fatal(err)
	}
	after := rows(t, a, ctx, p, pages.Query{})
	if len(after) != 3 || after[0].ID != id || len(after[0].Cells) != len(before[0].Cells) {
		t.Fatalf("rows after undo %+v", after)
	}
	// The whole table comes back, too.
	drop, err := a.Pages.DropCollection(ctx, p.ID, "deals", botActor(b))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Pages.AddRows(ctx, p.ID, "deals", []pages.AddRow{{}}, user); !errors.Is(err, pages.ErrNoData) {
		t.Fatalf("a deleted table takes rows: %v", err)
	}
	if _, _, err := a.Pages.Undo(ctx, p.ID, "deals", drop.Change.ID, user); err != nil || len(rows(t, a, ctx, p, pages.Query{})) != 3 {
		t.Fatalf("table back: %v", err)
	}
}

func TestColumnsKeepData(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	id := ev.Rows[0].ID
	do := func(in pages.ColumnsInput) error {
		_, err := a.Pages.ChangeColumns(ctx, p.ID, "deals", in, botActor(b))
		return err
	}
	// A rename: the filter of an old block still works.
	if err := do(pages.ColumnsInput{Change: []pages.ColumnChange{{Column: "Stage", Name: "Status", RenameOptions: map[string]string{"Open": "In talks"}}}}); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, a, ctx, p, pages.Query{Where: []string{"Stage is In talks"}}); len(got) != 2 {
		t.Fatalf("by the old name %d", len(got))
	}
	// A deleted column in use: clear errors, and the cells are kept.
	if err := do(pages.ColumnsInput{Delete: []string{"Value"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Pages.QueryRows(ctx, p.ID, "deals", pages.Query{Where: []string{"Value > 100"}}); err == nil || !strings.Contains(err.Error(), "was deleted") {
		t.Fatalf("filter on a deleted column: %v", err)
	}
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: id, Cells: map[string]any{"Value": 1.0}}}, user); err == nil || !strings.Contains(err.Error(), "was deleted") {
		t.Fatalf("write to a deleted column: %v", err)
	}
	if _, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Deals", Content: "```acorn\nview: chart\ndata: deals\nx: Status\ny: Value\n```"}); err != nil {
		t.Fatal(err)
	}
	pg, _ := a.Store.Page(ctx, p.ID)
	if notes := a.Pages.CheckBlocks(ctx, pg); len(notes) != 1 || !strings.Contains(notes[0], "was deleted") {
		t.Fatalf("notes %q", notes)
	}
	if err := do(pages.ColumnsInput{Restore: []string{"value"}}); err != nil || cell(t, a, ctx, p, id, "Value") != 1200.0 {
		t.Fatalf("restore: %v", err)
	}
	// Types change only when every value fits.
	if err := do(pages.ColumnsInput{Change: []pages.ColumnChange{{Column: "Name", Type: "number"}}}); err == nil || !strings.Contains(err.Error(), `"ACME"`) {
		t.Fatalf("bad retype: %v", err)
	}
	if err := do(pages.ColumnsInput{Change: []pages.ColumnChange{{Column: "Name", Type: "choice"}, {Column: "Value", Type: "text"}}}); err != nil {
		t.Fatal(err)
	}
	if cell(t, a, ctx, p, id, "Name") != "ACME" || cell(t, a, ctx, p, id, "Value") != "1200" {
		t.Fatal("retype lost values")
	}
	chs, _ := a.Store.CollectionChanges(ctx, ev.Collection.ID, store.ChangeFilter{Limit: 1})
	if _, _, err := a.Pages.Undo(ctx, p.ID, "deals", chs[0].ID, user); err != nil || cell(t, a, ctx, p, id, "Value") != 1200.0 {
		t.Fatalf("undo of a retype: %v", err)
	}
	// The columns end as they were, but cells were written: the history says what happened.
	if err := do(pages.ColumnsInput{Change: []pages.ColumnChange{{Column: "Value", Type: "text"}, {Column: "Value", Type: "number"}}}); err != nil {
		t.Fatal(err)
	}
	if chs, _ = a.Store.CollectionChanges(ctx, ev.Collection.ID, store.ChangeFilter{Limit: 1}); chs[0].Kind != domain.ChangeColumns || chs[0].Summary == "" {
		t.Fatalf("there and back %+v", chs[0])
	}
	if err := do(pages.ColumnsInput{Add: []pages.ColumnInput{{Name: "Note", After: "Name"}}, Order: []string{"Due"}}); err != nil {
		t.Fatal(err)
	}
	c, _ := a.Store.Collection(ctx, p.ID, "deals")
	if c.Columns[0].Name != "Due" || c.Columns[1].Name != "Name" || c.Columns[2].Name != "Note" {
		t.Fatalf("order %+v", c.Columns)
	}
}

func TestMoveRows(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	r := ev.Rows
	order := func() string {
		s := ""
		for _, x := range rows(t, a, ctx, p, pages.Query{}) {
			s += cell(t, a, ctx, p, x.ID, "Name").(string)[:1]
		}
		return s
	}
	move := func(e pages.RowEdit) domain.PageDataEvent {
		t.Helper()
		ev, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{e}, user)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	move(pages.RowEdit{ID: r[2].ID, First: true})
	if order() != "IAG" {
		t.Fatal(order())
	}
	move(pages.RowEdit{ID: r[2].ID, After: r[0].ID, Cells: map[string]any{"Stage": "Lost"}})
	if order() != "AIG" {
		t.Fatal(order())
	}
	// Without end between the same two rows: the positions are numbered again in time.
	renumbered := false
	for i := range 60 {
		x := r[i%2+1].ID
		renumbered = move(pages.RowEdit{ID: x, After: r[0].ID}).Reload || renumbered
		if got := order(); got != []string{"AGI", "AIG"}[i%2] {
			t.Fatalf("move %d: %s", i, got)
		}
	}
	if !renumbered {
		t.Fatal("positions were never numbered again")
	}
}

func TestPageVersionsAndData(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: ev.Rows[0].ID, Cells: map[string]any{"Value": 7.0}}}, user); err != nil {
		t.Fatal(err)
	}
	// Data changes make no version of the page; the page counts as changed.
	pg, _ := a.Store.Page(ctx, p.ID)
	if pg.Version != 1 || pg.UpdatedBy != "data" || pg.UpdatedAt.Before(p.UpdatedAt) {
		t.Fatalf("page %+v", pg)
	}
	if _, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Deals", Content: "gone"}); err != nil {
		t.Fatal(err)
	}
	// Restoring an old text never touches the rows.
	if _, err := a.Pages.Restore(ctx, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	if cell(t, a, ctx, p, ev.Rows[0].ID, "Value") != 7.0 {
		t.Fatal("restore changed the data")
	}
	if err := a.Pages.Delete(ctx, pg); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"collections", "collection_rows", "collection_changes"} {
		var n int
		if err := a.Store.DB().QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d left (%v)", table, n, err)
		}
	}
}

func TestDataEvents(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	sub, _, _, _ := a.Bus.Subscribe(0, 100)
	defer sub.Close()
	p, ev := deals(t, a, ctx, b)
	script := pages.UserActor("page")
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: ev.Rows[0].ID, Cells: map[string]any{"Stage": "Won"}}}, script); err != nil {
		t.Fatal(err)
	}
	// The same values again: no change, no event.
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: ev.Rows[0].ID, Cells: map[string]any{"Stage": "Won"}}}, user); err != nil {
		t.Fatal(err)
	}
	var got []domain.PageDataEvent
	for len(sub.C) > 0 {
		if e := <-sub.C; e.Type == events.TypePageData {
			var ev domain.PageDataEvent
			if err := json.Unmarshal(e.Data, &ev); err != nil {
				t.Fatal(err)
			}
			got = append(got, ev)
		}
	}
	if len(got) != 2 {
		t.Fatalf("%d events", len(got))
	}
	ch := got[1].Change
	if ch.Author.Type != domain.AuthorUser || ch.Via != "page" || ch.Summary != "Set Stage of “ACME” to Won" ||
		len(ch.Details) != 1 || ch.Details[0].From != "Open" || ch.Details[0].To != "Won" {
		t.Fatalf("change %+v", ch)
	}
}

func TestLongTable(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, _ := deals(t, a, ctx, b)
	for i := range 4 {
		add := make([]pages.AddRow, pages.MaxRowsPerCall)
		for k := range add {
			add[k].Cells = map[string]any{"Name": fmt.Sprintf("Deal %04d", i*len(add)+k), "Stage": []string{"Open", "Won", "Lost"}[k%3], "Value": float64(k)}
		}
		if _, err := a.Pages.AddRows(ctx, p.ID, "deals", add, user); err != nil {
			t.Fatal(err)
		}
	}
	q := pages.Query{Where: []string{"Stage is Won", "Value > 100"}, Sort: "Value desc, Name", Limit: 50}
	r, err := a.Pages.QueryRows(ctx, p.ID, "deals", q)
	if err != nil {
		t.Fatal(err)
	}
	// Four rows for each value from 499 down to 103, by three.
	first, last := cell(t, a, ctx, p, r.Rows[0].ID, "Name"), cell(t, a, ctx, p, r.Rows[len(r.Rows)-1].ID, "Name")
	if r.Total != 4*133+1 || len(r.Rows) != 50 || first != "Deal 0499" || last != "Deal 0963" {
		t.Errorf("%d of %d rows, from %v to %v", len(r.Rows), r.Total, first, last)
	}
	if _, err := a.Pages.AddRows(ctx, p.ID, "deals", make([]pages.AddRow, pages.MaxRowsPerCall+1), user); !refused(err) {
		t.Errorf("one row too many in a call: %v", err)
	}
}

func TestHistoryNamesTheRowThatChanged(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	acme, initech := ev.Rows[0].ID, ev.Rows[2].ID
	ev, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: acme, Cells: map[string]any{"Name": "ACME"}}, {ID: initech, First: true}}, user)
	if err != nil || ev.Change.Summary != "Moved “Initech”" {
		t.Errorf("move: %+v %v", ev.Change, err)
	}
	ev, err = a.Pages.AddRows(ctx, p.ID, "deals", []pages.AddRow{{Cells: map[string]any{"Name": "Hooli"}}, {ID: acme}}, user)
	if err != nil || ev.Change.Summary != "Added “Hooli”" {
		t.Errorf("add: %+v %v", ev.Change, err)
	}
}

func TestAddRowsInAPlace(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	name := func(n string) map[string]any { return map[string]any{"Name": n} }
	if _, err := a.Pages.AddRows(ctx, p.ID, "deals", []pages.AddRow{{Cells: name("X"), First: true}, {Cells: name("Y"), After: ev.Rows[0].ID},
		{ID: "rowzrowz", Cells: name("Z")}, {Cells: name("W"), After: "rowzrowz"}, {Cells: name("V"), After: ev.Rows[0].ID}}, user); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows(t, a, ctx, p, pages.Query{}) {
		got = append(got, cell(t, a, ctx, p, r.ID, "Name").(string))
	}
	if s := strings.Join(got, " "); s != "X ACME V Y Globex Initech Z W" {
		t.Error(s)
	}
}

func TestANewTableKeepsTheSizeLimit(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, _ := deals(t, a, ctx, b)
	long := strings.Repeat("x", pages.MaxCell)
	big := make([]map[string]any, pages.MaxRowsPerCall)
	for i := range big {
		big[i] = map[string]any{"A": long, "B": long}
	}
	in := pages.NewCollection{Name: "big", Columns: []pages.ColumnInput{{Name: "A"}, {Name: "B"}}, Rows: big}
	if _, err := a.Pages.CreateCollection(ctx, p, in, user); !refused(err) || !strings.Contains(err.Error(), "full") {
		t.Fatalf("10 MB in a new table: %v", err)
	}
}

func TestAChoiceComesBackOnce(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, _ := deals(t, a, ctx, b)
	for _, cc := range []pages.ColumnChange{{DeleteOptions: []string{"Open"}}, {RenameOptions: map[string]string{"Won": "Open"}},
		{AddOptions: []domain.OptionInput{{Name: "Open"}}}} {
		cc.Column = "Stage"
		if _, err := a.Pages.ChangeColumns(ctx, p.ID, "deals", pages.ColumnsInput{Change: []pages.ColumnChange{cc}}, user); err != nil {
			t.Fatal(err)
		}
	}
	c, err := a.Store.Collection(ctx, p.ID, "deals")
	if err != nil {
		t.Fatal(err)
	}
	var live []string
	for _, o := range c.Columns[1].Options {
		if !o.Deleted {
			live = append(live, o.Name)
		}
	}
	if s := strings.Join(live, " "); s != "Open Lost" {
		t.Errorf("choices %s", s)
	}
}
