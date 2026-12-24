package acorntools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/pages"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

// Result sizes of the data tools.
const (
	dataQueryDefault = 50
	dataQueryMax     = 200
	dataResultBytes  = 24 << 10
)

// blockGuide tells bots how to show data on a page.
const blockGuide = "Show it on the page with a fenced code block of the language acorn, one `key: value` per line: view: table | board | list | calendar | chart, data: <name>, and as needed title, columns: A, B; filter: Stage is Open (several filter lines must all match); sort: Value desc; group: <choice column> (board); date: <date column> (calendar); chart: bar | line | pie with x: <column> and y: <number column> or count. A block with button: <label> and routine: <routine name>, message: <text to you> or task: <work for you in the background, for anything longer> is a button (style: primary for the main one). On an html page scripts use acorn.data.rows(name), .add(name, {…}), .update(name, id, {…}), .remove(name, id), .onChange(fn), and await acorn.action(\"key\") (gives {state: done | failed | cancelled} when the run ended) for buttons listed in <script type=\"application/json\" id=\"acorn-actions\">{\"key\": {\"label\": \"…\", \"routine\": \"…\"}}</script>."

// pageDataTools let a bot keep typed data on its pages.
func (p *Provider) pageDataTools() []tools.Tool {
	pageArg := str("The page name.")
	dataArg := str("Name of the data (may be left out when the page has only one).")
	rowValues := map[string]any{"type": "object", "description": "Values by column name. null empties a cell."}
	column := obj(map[string]any{
		"name":    str("Column name."),
		"type":    enum("Default text.", domain.ColumnTypes...),
		"unit":    str("Shown after a number, like € or kg."),
		"options": map[string]any{"type": "array", "description": "The choices of a choice column, in order.", "items": map[string]any{"type": "string"}},
		"after":   str("Put it behind this column."),
	}, "name")

	type createArgs struct {
		Page, Name, Title string
		Columns           []pages.ColumnInput
		Rows              []map[string]any
	}
	type addArgs struct {
		Page, Data string
		Rows       []map[string]any
	}
	type updateArgs struct {
		Page, Data string
		Rows       []struct {
			ID      string
			Version int
			Set     map[string]any
		}
	}
	type deleteArgs struct {
		Page, Data string
		IDs        []string `json:"ids"`
		WholeTable bool     `json:"whole_table"`
	}
	type queryArgs struct {
		Page, Data, Search, Sort string
		Where                    []string
		Columns                  []string
		GroupBy                  string `json:"group_by"`
		Sum                      string
		Limit, Offset            int
	}
	type columnsArgs struct {
		Page, Data, Title string
		Add               []pages.ColumnInput
		Change            []struct {
			Column        string
			Name          string
			Type          string
			Unit          *string
			AddOptions    []domain.OptionInput `json:"add_options"`
			RenameOptions map[string]string    `json:"rename_options"`
			DeleteOptions []string             `json:"delete_options"`
		}
		Delete, Restore, Order []string
	}
	type changesArgs struct {
		Page, Data string
		By         string
		SinceRev   int64 `json:"since_rev"`
		Limit      int
	}
	type undoArgs struct{ Page, Data, Change string }

	return []tools.Tool{
		{
			Name: "data_create", Kind: "acorn", Annotations: writes(),
			Description: "Make a table of data on one of your pages: a tracker. The user can edit, sort and filter it in the app and move cards on a board, and you change single rows without rewriting the page. Use it instead of a Markdown table for anything that lives on: deals, tasks, habits, reading lists, expenses. " + blockGuide,
			InputSchema: obj(map[string]any{
				"page":    str("The page name (page_write makes the page)."),
				"name":    str("Short id of the data, like \"deals\"."),
				"title":   str("Title shown to the user (optional)."),
				"columns": map[string]any{"type": "array", "items": column, "description": "The columns. Put the name of the thing first."},
				"rows":    map[string]any{"type": "array", "items": rowValues, "description": "The first rows (optional)."},
			}, "page", "name", "columns"),
			Handler: handler(func(ctx context.Context, call tools.Call, a createArgs) (tools.Result, error) {
				pg, err := p.ownPage(ctx, call.BotID, a.Page)
				if err != nil {
					return tools.Result{}, err
				}
				ev, err := p.Pages.CreateCollection(ctx, pg, pages.NewCollection{Name: a.Name, Title: a.Title, Columns: a.Columns, Rows: a.Rows}, p.dataActor(ctx, call))
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				msg := fmt.Sprintf("Made %q on the page %q: %s.", ev.Collection.Name, pg.Name, describeData(ev.Collection))
				if len(ev.Rows) > 0 && len(ev.Rows) <= 30 {
					msg += "\nRow ids: " + rowIDs(ev.Rows)
				}
				if !strings.Contains(domain.Deref(pg.Content), ev.Collection.Name) {
					msg += "\nThe page does not show it yet. Add a block with page_update, for example:\n```acorn\nview: table\ndata: " + ev.Collection.Name + "\n```"
				}
				return tools.Text(msg), nil
			}),
		},
		{
			Name: "data_add", Kind: "acorn", Annotations: writes(),
			Description: fmt.Sprintf("Add rows to the data of a page (at most %d at a time, all or none). Dates: 2026-12-22 or 2026-12-22T15:30 in the user's time zone. Choices by name.", pages.MaxRowsPerCall),
			InputSchema: obj(map[string]any{"page": pageArg, "data": dataArg,
				"rows": map[string]any{"type": "array", "items": rowValues}}, "page", "rows"),
			Handler: handler(func(ctx context.Context, call tools.Call, a addArgs) (tools.Result, error) {
				c, err := p.ownData(ctx, call.BotID, a.Page, a.Data)
				if err != nil {
					return tools.Result{}, err
				}
				rows := make([]pages.AddRow, len(a.Rows))
				for i, r := range a.Rows {
					rows[i].Cells = r
				}
				ev, err := p.Pages.AddRows(ctx, c.PageID, c.ID, rows, p.dataActor(ctx, call))
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				msg := fmt.Sprintf("%s. %q now has %d rows.", ev.Change.Summary, c.Name, ev.Collection.RowCount)
				if len(ev.Rows) <= 50 {
					msg += " Row ids: " + rowIDs(ev.Rows)
				}
				return tools.Text(msg), nil
			}),
		},
		{
			Name: "data_update", Kind: "acorn", Annotations: writes(),
			Description: "Change cells of rows; other cells stay as they are. Give the version you read with each row: if the user changed the same cell after that, nothing is changed and you are told their value, so you never overwrite a newer edit by accident. All rows change or none.",
			InputSchema: obj(map[string]any{"page": pageArg, "data": dataArg,
				"rows": map[string]any{"type": "array", "items": obj(map[string]any{
					"id":      str("The row id (data_query shows it)."),
					"version": num("The row version you read."),
					"set":     rowValues,
				}, "id", "set")}}, "page", "rows"),
			Handler: handler(func(ctx context.Context, call tools.Call, a updateArgs) (tools.Result, error) {
				c, err := p.ownData(ctx, call.BotID, a.Page, a.Data)
				if err != nil {
					return tools.Result{}, err
				}
				rows := make([]pages.RowEdit, len(a.Rows))
				for i, r := range a.Rows {
					rows[i] = pages.RowEdit{ID: r.ID, Version: r.Version, Cells: r.Set}
				}
				ev, err := p.Pages.UpdateRows(ctx, c.PageID, c.ID, rows, p.dataActor(ctx, call))
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				if ev.Change == nil {
					return tools.Text("Nothing changed: the cells already have these values."), nil
				}
				return tools.Text(ev.Change.Summary + "."), nil
			}),
		},
		{
			Name: "data_delete", Kind: "acorn", Annotations: writes(),
			Description: "Delete rows by id, or with whole_table the data itself. data_undo brings them back.",
			InputSchema: obj(map[string]any{"page": pageArg, "data": dataArg,
				"ids":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Row ids."},
				"whole_table": boolean("Delete the whole table with all rows.")}, "page"),
			Handler: handler(func(ctx context.Context, call tools.Call, a deleteArgs) (tools.Result, error) {
				c, err := p.ownData(ctx, call.BotID, a.Page, a.Data)
				if err != nil {
					return tools.Result{}, err
				}
				if a.WholeTable == (len(a.IDs) > 0) {
					return tools.Result{}, errors.New("give ids, or whole_table: true to delete the table itself")
				}
				var ev domain.PageDataEvent
				if a.WholeTable {
					ev, err = p.Pages.DropCollection(ctx, c.PageID, c.ID, p.dataActor(ctx, call))
				} else {
					ev, err = p.Pages.DeleteRows(ctx, c.PageID, c.ID, a.IDs, p.dataActor(ctx, call))
				}
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				if ev.Change == nil {
					return tools.Text("These rows were deleted before."), nil
				}
				return tools.Text(fmt.Sprintf("%s. data_undo with change %s brings it back.", ev.Change.Summary, ev.Change.ID)), nil
			}),
		},
		{
			Name: "data_query", Kind: "acorn", Annotations: readOnly(),
			Description: fmt.Sprintf("Read rows of a page's data, with filter, search and sort. where is a list of conditions that must all match: \"Stage is Open | Won\", \"Value >= 1000\", \"Due before today+7\", \"Name contains acme\", \"Owner is empty\", \"Done is not checked\". Shows %d rows unless you give limit (at most %d); offset reads on. For totals give group_by (and sum), which answers with counts instead of rows. Without data it lists what the page has.", dataQueryDefault, dataQueryMax),
			InputSchema: obj(map[string]any{"page": pageArg, "data": dataArg,
				"where":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"search":   str("Words that occur in the row."),
				"sort":     str("Like \"Value desc, Name\". Without it: the user's order."),
				"columns":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Only these columns."},
				"group_by": str("A column to count by."),
				"sum":      str("A number column to add up for each group."),
				"limit":    num("Rows to show."),
				"offset":   num("Rows to skip."),
			}, "page"),
			Handler: handler(func(ctx context.Context, call tools.Call, a queryArgs) (tools.Result, error) {
				pg, err := p.ownPage(ctx, call.BotID, a.Page)
				if err != nil {
					return tools.Result{}, err
				}
				if a.Data == "" {
					cs, err := p.Store.Collections(ctx, pg.ID)
					if err != nil {
						return tools.Result{}, err
					}
					if len(cs) != 1 {
						return listData(cs), nil
					}
				}
				c, err := p.Pages.FindCollection(ctx, pg.ID, a.Data)
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				if a.Limit <= 0 {
					a.Limit = dataQueryDefault
				}
				q := pages.Query{Where: a.Where, Search: a.Search, Sort: a.Sort, Limit: min(a.Limit, dataQueryMax), Offset: max(a.Offset, 0), GroupBy: a.GroupBy, Sum: a.Sum}
				res, err := p.Pages.QueryRows(ctx, pg.ID, c.ID, q)
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				p.markPage(ctx, call, pg)
				return p.queryText(ctx, res, q, a.Columns)
			}),
		},
		{
			Name: "data_columns", Kind: "acorn", Annotations: writes(),
			Description: "Change the columns of a page's data without losing any: add, rename or retype, delete (the data is kept and restore brings the column back), reorder, change the choices. A new type is refused when a value does not fit it. Views that use an old name keep working. All changes apply or none.",
			InputSchema: obj(map[string]any{"page": pageArg, "data": dataArg,
				"add": map[string]any{"type": "array", "items": column},
				"change": map[string]any{"type": "array", "items": obj(map[string]any{
					"column":         str("The column to change."),
					"name":           str("New name."),
					"type":           enum("New type.", domain.ColumnTypes...),
					"unit":           str("New unit."),
					"add_options":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"rename_options": map[string]any{"type": "object", "description": "Old choice name to new name."},
					"delete_options": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				}, "column")},
				"delete":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"restore": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Deleted columns to bring back."},
				"order":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Columns from the left."},
				"title":   str("New title of the table."),
			}, "page"),
			Handler: handler(func(ctx context.Context, call tools.Call, a columnsArgs) (tools.Result, error) {
				c, err := p.ownData(ctx, call.BotID, a.Page, a.Data)
				if err != nil {
					return tools.Result{}, err
				}
				in := pages.ColumnsInput{Add: a.Add, Delete: a.Delete, Restore: a.Restore, Order: a.Order, Title: a.Title}
				for _, x := range a.Change {
					in.Change = append(in.Change, pages.ColumnChange{Column: x.Column, Name: x.Name, Type: x.Type, Unit: x.Unit,
						AddOptions: x.AddOptions, RenameOptions: x.RenameOptions, DeleteOptions: x.DeleteOptions})
				}
				ev, err := p.Pages.ChangeColumns(ctx, c.PageID, c.ID, in, p.dataActor(ctx, call))
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				if ev.Change == nil {
					return tools.Text("Nothing changed."), nil
				}
				return tools.Text(fmt.Sprintf("%s. Now: %s.", ev.Change.Summary, describeData(ev.Collection)) + p.blockNotes(ctx, call.BotID, a.Page)), nil
			}),
		},
		{
			Name: "data_changes", Kind: "acorn", Annotations: readOnly(),
			Description: "See who changed what in a page's data, newest first: your changes and the user's edits in the app. by: \"user\" shows only the user's.",
			InputSchema: obj(map[string]any{"page": pageArg, "data": dataArg,
				"by":        enum("Whose changes.", "user", "bot"),
				"since_rev": num("Only changes after this rev."),
				"limit":     num("How many (default 20, at most 100)."),
			}, "page"),
			Handler: handler(func(ctx context.Context, call tools.Call, a changesArgs) (tools.Result, error) {
				c, err := p.ownData(ctx, call.BotID, a.Page, a.Data)
				if err != nil {
					return tools.Result{}, err
				}
				if a.Limit <= 0 {
					a.Limit = 20
				}
				_, chs, err := p.Pages.Changes(ctx, c.PageID, c.ID, store.ChangeFilter{AfterRev: a.SinceRev, AuthorType: a.By, Limit: min(a.Limit, 100)})
				if err != nil {
					return tools.Result{}, err
				}
				if len(chs) == 0 {
					return tools.Text("No changes."), nil
				}
				loc := usertz.Location(ctx, p.Store)
				var b strings.Builder
				fmt.Fprintf(&b, "%q is at rev %d.\n", c.Name, c.Rev)
				for _, ch := range chs {
					who := "you"
					if ch.Author.Type == domain.AuthorUser {
						who = "the user"
						if ch.Via == "page" {
							who = "the user, through a script of the page"
						}
					}
					fmt.Fprintf(&b, "- rev %d · %s · %s · %s (change %s)", ch.Rev, ch.CreatedAt.In(loc).Format("2006-01-02 15:04"), who, ch.Summary, ch.ID)
					if ch.UndoneBy != nil {
						b.WriteString(" · undone")
					}
					b.WriteByte('\n')
					for _, d := range ch.Details {
						if b.Len() > dataResultBytes {
							break
						}
						fmt.Fprintf(&b, "  %s of %q (row %s): %q → %q\n", d.Column, d.Row, d.RowID, domain.Truncate(d.From, 80), domain.Truncate(d.To, 80))
					}
				}
				return tools.Text(b.String()), nil
			}),
		},
		{
			Name: "data_undo", Kind: "acorn", Annotations: writes(),
			Description: "Take back one change of a page's data by its id (data_changes shows them). Cells that changed again since then keep the newer value.",
			InputSchema: obj(map[string]any{"page": pageArg, "data": str("Name of the data."), "change": str("The change id.")}, "page", "change"),
			Handler: handler(func(ctx context.Context, call tools.Call, a undoArgs) (tools.Result, error) {
				pg, err := p.ownPage(ctx, call.BotID, a.Page)
				if err != nil {
					return tools.Result{}, err
				}
				if a.Change == "" {
					return tools.Result{}, errors.New("give the change id (data_changes shows them)")
				}
				ref, err := p.Store.CollectionOfChange(ctx, pg.ID, a.Change)
				if err != nil {
					return tools.Result{}, errors.New("there is no such change on this page (data_changes shows them)")
				}
				ev, kept, err := p.Pages.Undo(ctx, pg.ID, ref, a.Change, p.dataActor(ctx, call))
				if err != nil {
					return tools.Result{}, dataErr(err)
				}
				msg := ev.Change.Summary + "."
				if kept > 0 {
					msg += fmt.Sprintf(" %d values changed again since then and stayed as they are.", kept)
				}
				return tools.Text(msg), nil
			}),
		},
	}
}

func (p *Provider) dataActor(ctx context.Context, call tools.Call) pages.Actor {
	a := pages.Actor{Author: domain.Author{Type: domain.AuthorBot, ID: &call.BotID}, TurnID: p.turnOf(call), ThreadID: p.callThread(ctx, call)}
	if b, err := p.Store.Bot(ctx, call.BotID); err == nil {
		a.Author = threads.BotAuthor(b)
	}
	return a
}

func (p *Provider) ownData(ctx context.Context, botID, page, data string) (domain.Collection, error) {
	pg, err := p.ownPage(ctx, botID, page)
	if err != nil {
		return domain.Collection{}, err
	}
	c, err := p.Pages.FindCollection(ctx, pg.ID, strings.TrimSpace(data))
	return c, dataErr(err)
}

// dataErr takes the package's error names out of a message for the model.
func dataErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, e := range []error{pages.ErrInvalid, pages.ErrNoData, pages.ErrRowGone} {
		msg = strings.ReplaceAll(msg, e.Error()+": ", "")
	}
	return errors.New(msg)
}

// blockNotes tells the bot what does not work on a page it just changed.
func (p *Provider) blockNotes(ctx context.Context, botID, page string) string {
	pg, err := p.Store.PageByName(ctx, botID, strings.TrimSpace(page))
	if err != nil {
		return ""
	}
	notes := p.Pages.CheckBlocks(ctx, pg)
	if len(notes) == 0 {
		return ""
	}
	return "\nTo fix on the page:\n- " + strings.Join(notes, "\n- ")
}

func describeData(c domain.Collection) string {
	var cols []string
	for _, col := range c.Columns {
		if col.Deleted {
			continue
		}
		d := fmt.Sprintf("%s (%s", col.Name, col.Type)
		if col.Type == domain.ColChoice {
			var o []string
			for _, x := range col.Options {
				if !x.Deleted {
					o = append(o, x.Name)
				}
			}
			d += ": " + strings.Join(o, " | ")
		}
		if col.Unit != "" {
			d += ", " + col.Unit
		}
		cols = append(cols, d+")")
	}
	return fmt.Sprintf("%d rows, columns %s", c.RowCount, strings.Join(cols, ", "))
}

func listData(cs []domain.Collection) tools.Result {
	var b strings.Builder
	for _, c := range cs {
		if !c.Deleted {
			fmt.Fprintf(&b, "- %s · %q · %s\n", c.Name, c.Title, describeData(c))
		}
	}
	if b.Len() == 0 {
		return tools.Text("This page has no data yet. data_create makes a table.")
	}
	return tools.Text(b.String())
}

func rowIDs(rows []domain.CollectionRow) string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return strings.Join(ids, ", ")
}

// queryText writes rows as one JSON object per line, small enough to read.
func (p *Provider) queryText(ctx context.Context, res pages.QueryResult, q pages.Query, only []string) (tools.Result, error) {
	c := res.Collection
	var b strings.Builder
	fmt.Fprintf(&b, "%q at rev %d: %s.\n", c.Name, c.Rev, describeData(c))
	if n := p.userEdits(ctx, c); n > 0 {
		fmt.Fprintf(&b, "The user made %d change(s) since your last one (data_changes shows them).\n", n)
	}
	if q.GroupBy != "" {
		fmt.Fprintf(&b, "%s.\n", rowsMatch(res.Total))
		for i, g := range res.Groups {
			if i == dataQueryMax {
				fmt.Fprintf(&b, "… and %d more groups\n", len(res.Groups)-i)
				break
			}
			v := g.Value
			if v == "" {
				v = "(empty)"
			}
			fmt.Fprintf(&b, "- %s: %d", domain.Truncate(v, 100), g.Count)
			if q.Sum != "" {
				fmt.Fprintf(&b, ", sum %s", string(domain.MustJSON(g.Sum)))
			}
			b.WriteByte('\n')
		}
		return tools.Text(b.String()), nil
	}
	want := map[string]bool{}
	for _, n := range only {
		col, err := pages.FindColumn(c, n)
		if err != nil {
			return tools.Result{}, dataErr(err)
		}
		want[col.ID] = true
	}
	shown := 0
	for _, r := range res.Rows {
		line := rowLine(c, r, want)
		if shown > 0 && b.Len()+len(line) > dataResultBytes {
			break
		}
		b.WriteString(line)
		shown++
	}
	switch {
	case res.Total == 0:
		b.WriteString("No row matches.")
	case q.Offset+shown < res.Total:
		fmt.Fprintf(&b, "Rows %d to %d of %d. Read on with offset %d.", q.Offset+1, q.Offset+shown, res.Total, q.Offset+shown)
	case shown == 0:
		fmt.Fprintf(&b, "There are only %d rows that match.", res.Total)
	default:
		fmt.Fprintf(&b, "%s.", rowsMatch(res.Total))
	}
	return tools.Text(b.String()), nil
}

// rowLine is {"id":…,"version":…,<column>:<value>…} in the order of the
// columns; empty cells are left out, long texts cut.
func rowLine(c domain.Collection, r domain.CollectionRow, want map[string]bool) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"id":%q,"version":%d`, r.ID, r.Version)
	for _, col := range c.Columns {
		v := r.Cells[col.ID]
		if col.Deleted || v == nil || len(want) > 0 && !want[col.ID] {
			continue
		}
		v = pages.CellForBot(col, v)
		if s, ok := v.(string); ok {
			v = domain.Truncate(s, 1000)
		}
		k, _ := json.Marshal(col.Name)
		var val bytes.Buffer
		enc := json.NewEncoder(&val)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v)
		fmt.Fprintf(&b, ",%s:%s", k, bytes.TrimSpace(val.Bytes()))
	}
	b.WriteString("}\n")
	return b.String()
}

// userEdits counts the user's changes after the bot's last one.
func (p *Provider) userEdits(ctx context.Context, c domain.Collection) int {
	chs, err := p.Store.CollectionChanges(ctx, c.ID, store.ChangeFilter{Limit: 50})
	if err != nil {
		return 0
	}
	for i, ch := range chs {
		if ch.Author.Type != domain.AuthorUser {
			return i
		}
	}
	return len(chs)
}

func rowsMatch(n int) string {
	if n == 1 {
		return "1 row matches"
	}
	return fmt.Sprintf("%d rows match", n)
}
