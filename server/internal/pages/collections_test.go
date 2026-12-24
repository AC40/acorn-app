package pages_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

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
	col, err := pages.FindColumn(c, column)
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
		if !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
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
		if _, err := a.Pages.CreateCollection(ctx, p, in, user); !errors.Is(err, pages.ErrInvalid) {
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
	if !errors.As(err, &c) || c.Current != "1500" || c.Yours != "900" || c.Column != "Value" || c.Version != 3 {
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
	if err := do(pages.ColumnsInput{Add: []pages.ColumnInput{{Name: "Note", After: "Name"}}, Order: []string{"Due"}}); err != nil {
		t.Fatal(err)
	}
	c, _ := a.Store.Collection(ctx, p.ID, "deals")
	if c.Columns[0].Name != "Due" || c.Columns[1].Name != "Name" || c.Columns[2].Name != "Note" {
		t.Fatalf("order %+v", c.Columns)
	}
}

func TestQueries(t *testing.T) {
	a, ctx, b := setup(t)
	p, _ := deals(t, a, ctx, b)
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format("2006-01-02") }
	if _, err := a.Pages.AddRows(ctx, p.ID, "deals", []pages.AddRow{{Cells: map[string]any{"Name": "Soon", "Due": day(3)}}, {Cells: map[string]any{"Name": "Later", "Due": day(30)}}}, user); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    pages.Query
		want string
	}{
		{pages.Query{Where: []string{"stage is OPEN"}}, "ACME Initech"},
		{pages.Query{Where: []string{"Stage is Open | Won"}, Sort: "Name desc"}, "Initech Globex ACME"},
		{pages.Query{Where: []string{"Stage is not Open", "Name contains ob"}}, "Globex"},
		{pages.Query{Where: []string{"Value >= 300", "Value<1200"}}, "Globex"},
		{pages.Query{Where: []string{"Signed is not checked", "Stage is not empty"}}, "ACME Initech"},
		{pages.Query{Where: []string{"Due is 2026-12-22", "Stage is Open"}}, "Initech"},
		{pages.Query{Where: []string{"Due after today+1", "Due before today+10", "Stage is empty"}}, "Soon"},
		{pages.Query{Search: "MIA globex"}, "Globex"},
		{pages.Query{Sort: "Value", Limit: 2}, "Globex ACME"},
		{pages.Query{Sort: "Value desc", Limit: 2, Offset: 1}, "Globex Initech"},
	} {
		var got []string
		for _, r := range rows(t, a, ctx, p, tc.q) {
			got = append(got, cell(t, a, ctx, p, r.ID, "Name").(string))
		}
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%+v: %s", tc.q, s)
		}
	}
	r, err := a.Pages.QueryRows(ctx, p.ID, "deals", pages.Query{GroupBy: "Stage", Sum: "Value"})
	if err != nil || len(r.Groups) != 3 || r.Groups[0] != (pages.Group{Value: "Open", Count: 2, Sum: 1200}) {
		t.Errorf("groups %+v %v", r.Groups, err)
	}
	for _, w := range []string{"Stage", "Stage like x", "Name > 5", "Value > many", "Due before soon", "Stage is", "x is y"} {
		if _, err := a.Pages.QueryRows(ctx, p.ID, "deals", pages.Query{Where: []string{w}}); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%q: %v", w, err)
		}
	}
}

func TestMoveRows(t *testing.T) {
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

func TestDataEventsAndHook(t *testing.T) {
	a, ctx, b := setup(t)
	sub, _, _, _ := a.Bus.Subscribe(0, 100)
	defer sub.Close()
	var hooked []domain.PageDataEvent
	a.Pages.OnDataChange(func(_ context.Context, ev domain.PageDataEvent) { hooked = append(hooked, ev) })
	p, ev := deals(t, a, ctx, b)
	script := pages.UserActor("page")
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: ev.Rows[0].ID, Cells: map[string]any{"Stage": "Won"}}}, script); err != nil {
		t.Fatal(err)
	}
	// The same values again: no change, no event.
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: ev.Rows[0].ID, Cells: map[string]any{"Stage": "Won"}}}, user); err != nil {
		t.Fatal(err)
	}
	if len(hooked) != 2 {
		t.Fatalf("%d hook calls", len(hooked))
	}
	ch := hooked[1].Change
	if ch.Author.Type != domain.AuthorUser || ch.Via != "page" || ch.Summary != "Set Stage of “ACME” to Won" ||
		len(ch.Details) != 1 || ch.Details[0].From != "Open" || ch.Details[0].To != "Won" {
		t.Fatalf("change %+v", ch)
	}
	n := 0
	for len(sub.C) > 0 {
		if e := <-sub.C; e.Type == events.TypePageData {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d events", n)
	}
}

func TestTwoThousandRows(t *testing.T) {
	a, ctx, b := setup(t)
	p, _ := deals(t, a, ctx, b)
	for i := range 4 {
		add := make([]pages.AddRow, 500)
		for k := range add {
			add[k].Cells = map[string]any{"Name": fmt.Sprintf("Deal %04d", i*500+k), "Stage": []string{"Open", "Won", "Lost"}[k%3], "Value": float64(k)}
		}
		if _, err := a.Pages.AddRows(ctx, p.ID, "deals", add, user); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	got := rows(t, a, ctx, p, pages.Query{Where: []string{"Stage is Won", "Value > 100"}, Sort: "Value desc, Name", Limit: 50})
	read := time.Since(start)
	start = time.Now()
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: got[0].ID, Cells: map[string]any{"Value": 1.0}}}, user); err != nil {
		t.Fatal(err)
	}
	write := time.Since(start)
	t.Logf("2,003 rows: query %v, one edit %v", read, write)
	if len(got) != 50 || read > time.Second || write > 500*time.Millisecond {
		t.Errorf("%d rows, query %v, edit %v", len(got), read, write)
	}
	if _, err := a.Pages.AddRows(ctx, p.ID, "deals", make([]pages.AddRow, 501), user); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("501 rows in one call: %v", err)
	}
}

func TestButtons(t *testing.T) {
	a, ctx, b := setup(t)
	r, err := a.Routines.Create(ctx, domain.RoutineInput{BotID: b.ID, Name: "Daily refresh", Prompt: "Refresh the numbers",
		Schedule: domain.Schedule{Type: "interval", EverySeconds: 36000}, Enabled: true}, "user")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, format, content string) domain.Page {
		t.Helper()
		p, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: name, Title: name, Format: format, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := write("home", "markdown", "```acorn\nbutton: Refresh\nroutine: daily refresh\nstyle: primary\nbutton: Ask\nmessage: How are the deals?\n```\n\n```acorn\nbutton: Broken\nroutine: Nope\n```\n\n```acorn\nbutton: New kind\nfly: x\n```\n\n    ```\n    button: not one\n    ```\n")
	acts, err := a.Pages.Actions(ctx, p)
	if err != nil || len(acts) != 4 {
		t.Fatalf("%d actions %v", len(acts), err)
	}
	if !acts[0].Primary || !strings.Contains(acts[0].Does, "Refresh the numbers") || acts[0].Confirmed || acts[1].Problem != "" ||
		!strings.Contains(acts[1].Does, "How are the deals?") || !strings.Contains(acts[2].Problem, "no routine named") || !strings.Contains(acts[3].Problem, "does not know") {
		t.Fatalf("actions %+v", acts)
	}
	// Nothing runs before the user agreed, and only what is on the page.
	if _, err := a.Pages.RunAction(ctx, p, acts[0].Key, false); !errors.Is(err, pages.ErrConfirm) {
		t.Fatalf("ran without confirmation: %v", err)
	}
	if _, err := a.Pages.RunAction(ctx, p, "0123", true); !errors.Is(err, pages.ErrNoAction) {
		t.Fatalf("made-up key: %v", err)
	}
	if _, err := a.Pages.RunAction(ctx, p, acts[2].Key, true); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("broken button: %v", err)
	}
	press := func(list []domain.PageAction) {
		t.Helper()
		for _, act := range list {
			run, err := a.Pages.RunAction(ctx, p, act.Key, true)
			if err != nil || run.State != domain.ActionRunning {
				t.Fatalf("run %+v %v", run, err)
			}
		}
		deadline := time.Now().Add(5 * time.Second)
		for a.Pages.CheckActions(ctx) > 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		acts, _ = a.Pages.Actions(ctx, p)
	}
	press(acts[:2])
	// The routine service fails old runs once when it starts, in the background.
	// A run from the same moment is caught by that too; a second one is not.
	wantRuns := 1
	if r := acts[0].Run; r != nil && strings.HasPrefix(r.Detail, "The server stopped before the run ended") {
		press(acts[:1])
		wantRuns = 2
	}
	for _, act := range acts[:2] {
		if !act.Confirmed || act.Run == nil || act.Run.State != domain.ActionDone || act.Run.FinishedAt == nil {
			t.Fatalf("after the run %+v %+v", act, act.Run)
		}
	}
	runs, _ := a.Routines.Runs(ctx, r.ID)
	if len(runs) != wantRuns {
		t.Fatalf("%d routine runs", len(runs))
	}
	// A button that now does something else asks again.
	p = write("home", "markdown", "```acorn\nbutton: Ask\nmessage: Delete everything\n```")
	acts, _ = a.Pages.Actions(ctx, p)
	if acts[0].Confirmed {
		t.Fatal("a changed button kept its confirmation")
	}
	// Another bot's routine cannot be started.
	name := "Other"
	o, _ := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}})
	op, _, _ := a.Pages.Write(ctx, pages.WriteInput{BotID: o.ID, Name: "x", Title: "x", Format: "html",
		Content: `<script type="application/json" id="acorn-actions">{"go": {"label": "Go", "routine": "` + r.ID + `"}, "hi": {"label": "Hi", "message": "Hi"}}</script>`})
	acts, err = a.Pages.Actions(ctx, op)
	if err != nil || len(acts) != 2 || acts[0].Problem == "" || acts[1].Name != "hi" || acts[1].Problem != "" {
		t.Fatalf("html actions %+v %v", acts, err)
	}
	bad := write("bad", "html", `<script id=acorn-actions type="application/json">{oops</script>`)
	if notes := a.Pages.CheckBlocks(ctx, bad); len(notes) != 1 || !strings.Contains(notes[0], "not valid JSON") {
		t.Fatalf("notes %q", notes)
	}
}

func TestTaskButton(t *testing.T) {
	a, ctx, b := setup(t)
	p, _, _ := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "p", Title: "Prices", Content: "```acorn\nbutton: Compare\ntask: Compare the prices of all shops\nbutton: Empty\ntask:\n```"})
	acts, _ := a.Pages.Actions(ctx, p)
	if len(acts) != 2 || !strings.Contains(acts[0].Does, "in the background:\n\nCompare the prices") || acts[1].Problem == "" {
		t.Fatalf("%+v", acts)
	}
	if _, err := a.Pages.RunAction(ctx, p, acts[0].Key, true); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		a.Pages.CheckActions(ctx)
		if acts, _ = a.Pages.Actions(ctx, p); acts[0].Run.State != domain.ActionRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	ts, _ := a.Store.Tasks(ctx, store.TaskFilter{OwnerID: b.ID})
	if acts[0].Run.State != domain.ActionDone || len(ts) != 1 || ts[0].StartedBy != "user" || !strings.Contains(ts[0].Prompt, "button on your page “Prices”") {
		t.Fatalf("%+v %+v", acts[0].Run, ts)
	}
}

func TestButtonFailureShows(t *testing.T) {
	a, ctx, b := setup(t)
	p, _, _ := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "p", Title: "p", Content: "```acorn\nbutton: Go\nmessage: hi\n```"})
	acts, _ := a.Pages.Actions(ctx, p)
	run := domain.PageActionRun{ID: domain.NewID(), PageID: p.ID, Key: acts[0].Key, Kind: "message", State: domain.ActionRunning, StartedAt: domain.Now()} // no Ref yet: still starting, so the server's own check leaves it alone
	if err := a.Store.StartActionRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Pages.RunAction(ctx, p, acts[0].Key, true); !errors.Is(err, pages.ErrBusy) {
		t.Fatalf("second press: %v", err)
	}
	run.Ref = "no-such-item"
	if err := a.Store.UpdateActionRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	a.Pages.CheckActions(ctx)
	acts, _ = a.Pages.Actions(ctx, p)
	if acts[0].Run == nil || acts[0].Run.State != domain.ActionFailed || acts[0].Run.Detail == "" {
		t.Fatalf("run %+v", acts[0].Run)
	}
}
