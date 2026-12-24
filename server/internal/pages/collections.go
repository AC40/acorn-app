package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/usertz"
)

// eventRows is how many changed rows an event carries; with more, clients
// read the collection again.
const eventRows = 200

// detailsKept is how many changed cells a history entry shows.
const detailsKept = 20

// Conflict is returned when a cell changed after the version an edit was
// based on. Nothing of the edit is stored.
type Conflict struct {
	RowID, Row, Column string
	Yours, Current     string
	By                 domain.Author
	Version            int // the row's version now
}

func (c *Conflict) Error() string {
	return fmt.Sprintf("%s changed %s of %q to %q in the meantime (row %s is now version %d). Nothing was changed. Read the row again and decide which value is right",
		authorName(c.By), c.Column, c.Row, domain.Truncate(c.Current, 80), c.RowID, c.Version)
}

func authorName(a domain.Author) string {
	if a.Type == domain.AuthorUser {
		return "The user"
	}
	if n := domain.Deref(a.Name); n != "" {
		return n
	}
	return "The bot"
}

// Actor is who changes data.
type Actor struct {
	Author domain.Author
	// Via is "page" when a script of the page asked for it in the user's name.
	Via string
	// The bot's turn and thread, for the page card ("" = no card).
	TurnID, ThreadID string
}

// UserActor is the user; via is "page" for a script of an HTML page.
func UserActor(via string) Actor {
	if via != "page" {
		via = ""
	}
	return Actor{Author: threads.UserAuthor(), Via: via}
}

// OnDataChange registers a hook that is called after every change of page
// data, in order and after it is stored. It is the place for "when the user
// edits a page" triggers: look at Change.Author, Change.Via and
// Change.Details. The hook must return quickly and must not change page data
// itself (start a goroutine for that).
func (s *Service) OnDataChange(fn func(ctx context.Context, ev domain.PageDataEvent)) {
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	s.dataHooks = append(s.dataHooks, fn)
}

func (s *Service) loc(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }

// missing turns "not found" into a message that lists what there is.
func (s *Service) missing(ctx context.Context, pageID, ref string, err error) error {
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	cs, lerr := s.Store.Collections(ctx, pageID)
	if lerr != nil {
		return err
	}
	var names []string
	for _, c := range cs {
		if !c.Deleted {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("%w: this page has no data yet", ErrNoData)
	}
	return fmt.Errorf("%w: this page has no data named %q; it has: %s", ErrNoData, ref, strings.Join(names, ", "))
}

// ErrNoData is returned for a collection that does not exist on the page.
var ErrNoData = errors.New("no such data")

// FindCollection returns a live collection of a page by name or id; with ref
// "" the only one there is.
func (s *Service) FindCollection(ctx context.Context, pageID, ref string) (domain.Collection, error) {
	if ref == "" {
		cs, err := s.Store.Collections(ctx, pageID)
		if err != nil {
			return domain.Collection{}, err
		}
		cs = slices.DeleteFunc(cs, func(c domain.Collection) bool { return c.Deleted })
		if len(cs) == 1 {
			return cs[0], nil
		}
		return domain.Collection{}, s.missing(ctx, pageID, "", store.ErrNotFound)
	}
	c, err := s.Store.Collection(ctx, pageID, ref)
	if err == nil && c.Deleted {
		return c, fmt.Errorf("%w: %q was deleted (data_undo brings it back)", ErrNoData, c.Name)
	}
	return c, s.missing(ctx, pageID, ref, err)
}

// NewCollection describes a collection to create.
type NewCollection struct {
	Name, Title string
	Columns     []ColumnInput
	Rows        []map[string]any // by column name
}

// CreateCollection makes a collection on a page.
func (s *Service) CreateCollection(ctx context.Context, p domain.Page, in NewCollection, by Actor) (domain.PageDataEvent, error) {
	none := domain.PageDataEvent{}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = NameFrom(in.Title)
	}
	if !ValidName(name) {
		return none, invalid("the name %q is not valid: use lowercase letters, digits and hyphens, like \"deals\"", name)
	}
	if strings.TrimSpace(in.Title) == "" {
		in.Title = strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "-", " ")
	}
	title, err := checkTitle(in.Title)
	if err != nil {
		return none, err
	}
	if len(in.Columns) == 0 {
		return none, invalid("give at least one column")
	}
	if len(in.Rows) > MaxRowsPerCall {
		return none, invalid("at most %d rows at a time; add the rest with data_add", MaxRowsPerCall)
	}
	var cols []domain.Column
	for _, ci := range in.Columns {
		c, err := newColumn(ci, cols)
		if err != nil {
			return none, err
		}
		if c.Type == domain.ColChoice && len(ci.Options) == 0 {
			// Choices that only the first rows name.
			for _, r := range in.Rows {
				for k, v := range r {
					if t, ok := v.(string); ok && foldName(k) == foldName(c.Name) && strings.TrimSpace(t) != "" {
						if err := addOptions(&c, []domain.OptionInput{{Name: t}}); err != nil {
							return none, err
						}
					}
				}
			}
		}
		cols = append(cols, c)
	}
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	cs, err := s.Store.Collections(ctx, p.ID)
	if err != nil {
		return none, err
	}
	live := 0
	for _, c := range cs {
		if !c.Deleted {
			live++
			if c.Name == name {
				return none, invalid("this page already has data named %q (%d rows); change it with data_add, data_update and data_columns", name, c.RowCount)
			}
		}
	}
	if live >= MaxCollections {
		return none, invalid("a page holds at most %d tables", MaxCollections)
	}
	now := domain.Now()
	c := domain.Collection{ID: domain.NewID(), PageID: p.ID, BotID: p.BotID, Name: name, Title: title, Columns: cols, CreatedAt: now}
	ch := &domain.CollectionChange{Kind: domain.ChangeCreate, Author: by.Author, Via: by.Via, Rows: len(in.Rows),
		Summary: fmt.Sprintf("Made the table with %s", plural(len(in.Rows), "row"))}
	var rows []domain.CollectionRow
	for i, r := range in.Rows {
		cells, err := s.cells(cols, r, s.loc(ctx))
		if err != nil {
			return none, fmt.Errorf("row %d: %w", i+1, err)
		}
		row := newRow(shortID("r"), cells, float64(i+1), by, now)
		rows = append(rows, row)
		ch.Ops = append(ch.Ops, domain.ChangeOp{Op: "add", Row: row.ID, After: row.Cells})
	}
	c, err = s.Store.CreateCollection(ctx, c, rows, ch)
	if err != nil {
		return none, err
	}
	return s.dataChanged(ctx, c, ch, rows, nil, false, by), nil
}

func newRow(id string, cells map[string]any, pos float64, by Actor, now time.Time) domain.CollectionRow {
	r := domain.CollectionRow{ID: id, Version: 1, Cells: map[string]any{}, CellVersions: map[string]int{}, Position: pos,
		CreatedAt: now, UpdatedAt: now, UpdatedBy: by.Author}
	for k, v := range cells {
		if v != nil {
			r.Cells[k] = v
			r.CellVersions[k] = 1
		}
	}
	return r
}

// cells checks values given by column name (or id) and keys them by column id.
func (s *Service) cells(cols []domain.Column, in map[string]any, loc *time.Location) (map[string]any, error) {
	out := map[string]any{}
	for _, k := range sortedKeys(in) {
		c, err := findColumn(cols, k)
		if err != nil {
			return nil, err
		}
		if _, twice := out[c.ID]; twice {
			return nil, invalid("the column %q is given twice", c.Name)
		}
		v, err := parseCell(c, in[k], loc)
		if err != nil {
			return nil, err
		}
		out[c.ID] = v
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// AddRow is a row to add.
type AddRow struct {
	// ID can be chosen by a client, so that a repeated request adds the row
	// once (lowercase letters and digits). "" = the server makes one.
	ID    string         `json:"id"`
	Cells map[string]any `json:"cells"`
	// After puts the row behind this one; First at the top. Default: the end.
	After string `json:"after"`
	First bool   `json:"first"`
}

var rowIDRe = regexp.MustCompile(`^[a-z0-9]{6,32}$`)

// AddRows adds rows, all or none.
func (s *Service) AddRows(ctx context.Context, pageID, ref string, in []AddRow, by Actor) (domain.PageDataEvent, error) {
	if len(in) == 0 {
		return domain.PageDataEvent{}, invalid("give at least one row")
	}
	if len(in) > MaxRowsPerCall {
		return domain.PageDataEvent{}, invalid("at most %d rows at a time", MaxRowsPerCall)
	}
	return s.change(ctx, pageID, ref, by, func(e *edit) error {
		all, err := e.t.Rows()
		if err != nil {
			return err
		}
		if len(all)+len(in) > MaxRows {
			return invalid("a table holds at most %d rows; it has %d", MaxRows, len(all))
		}
		e.ch.Kind = domain.ChangeAdd
		for i, a := range in {
			if a.ID == "" {
				a.ID = shortID("r")
			} else if !rowIDRe.MatchString(a.ID) {
				return invalid("the row id %q is not valid", domain.Truncate(a.ID, 40))
			}
			if old, err := e.t.Row(a.ID); err == nil {
				if !old.Deleted {
					e.rows = append(e.rows, old) // the same request again
				}
				continue
			}
			cells, err := s.cells(e.t.C.Columns, a.Cells, e.loc)
			if err != nil {
				if len(in) > 1 {
					return fmt.Errorf("row %d: %w", i+1, err)
				}
				return err
			}
			pos := 1.0
			if len(all) > 0 {
				pos = all[len(all)-1].Position + 1
			}
			if a.First || a.After != "" {
				if pos, err = e.place(&all, a.After, ""); err != nil {
					return err
				}
			}
			r := newRow(a.ID, cells, pos, by, e.now)
			if err := e.t.Insert(r); err != nil {
				return err
			}
			all = append(all, r)
			slices.SortFunc(all, func(a, b domain.CollectionRow) int {
				if a.Position < b.Position {
					return -1
				}
				return 1
			})
			e.did(domain.ChangeOp{Op: "add", Row: r.ID, After: r.Cells}, r)
		}
		if n := len(e.ch.Ops); n == 1 {
			e.ch.Summary = fmt.Sprintf("Added “%s”", rowLabel(e.t.C.Columns, e.rows[len(e.rows)-1]))
		} else {
			e.ch.Summary = "Added " + plural(n, "row")
		}
		return nil
	})
}

// RowEdit changes cells of one row, and can move it.
type RowEdit struct {
	ID string `json:"id"`
	// Version is the row version the edit is based on (0 = do not check).
	// Only a newer change of the same cell is a conflict.
	Version int            `json:"version"`
	Cells   map[string]any `json:"cells"`
	// After and Before move the row next to another one; First to the top.
	After  string `json:"after"`
	Before string `json:"before"`
	First  bool   `json:"first"`
}

// UpdateRows changes cells of rows, all or none. A cell that changed after
// the version an edit names gives a *Conflict.
func (s *Service) UpdateRows(ctx context.Context, pageID, ref string, in []RowEdit, by Actor) (domain.PageDataEvent, error) {
	if len(in) == 0 {
		return domain.PageDataEvent{}, invalid("give at least one row to change")
	}
	if len(in) > MaxRowsPerCall {
		return domain.PageDataEvent{}, invalid("at most %d rows at a time", MaxRowsPerCall)
	}
	return s.change(ctx, pageID, ref, by, func(e *edit) error {
		e.ch.Kind = domain.ChangeUpdate
		seen := map[string]bool{}
		for _, u := range in {
			if seen[u.ID] {
				return invalid("the row %s is given twice", u.ID)
			}
			seen[u.ID] = true
			r, err := e.row(u.ID)
			if err != nil {
				return err
			}
			cells, err := s.cells(e.t.C.Columns, u.Cells, e.loc)
			if err != nil {
				return err
			}
			op := domain.ChangeOp{Op: "cells", Row: r.ID, Before: map[string]any{}, After: map[string]any{}}
			label := rowLabel(e.t.C.Columns, r)
			for _, id := range sortedKeys(cells) {
				v := cells[id]
				if r.Cells[id] == v {
					continue
				}
				col, _ := findColumn(e.t.C.Columns, id)
				if u.Version > 0 && r.CellVersions[id] > u.Version {
					return &Conflict{RowID: r.ID, Row: label, Column: col.Name, Yours: cellText(col, v),
						Current: cellText(col, r.Cells[id]), By: r.UpdatedBy, Version: r.Version}
				}
				e.detail(r.ID, label, col, r.Cells[id], v)
				op.Before[id], op.After[id] = r.Cells[id], v
			}
			if u.After != "" || u.Before != "" || u.First {
				all, err := e.t.Rows()
				if err != nil {
					return err
				}
				all = slices.DeleteFunc(all, func(x domain.CollectionRow) bool { return x.ID == r.ID })
				pos, err := e.place(&all, u.After, u.Before)
				if err != nil {
					return err
				}
				if pos != r.Position {
					old := r.Position
					op.PosBefore, op.PosAfter = &old, &pos
				}
			}
			if len(op.After) == 0 && op.PosAfter == nil {
				e.rows = append(e.rows, r)
				continue
			}
			e.apply(&r, op.After, op.PosAfter)
			if err := e.t.Save(r); err != nil {
				return err
			}
			e.did(op, r)
		}
		d := e.ch.Details
		switch {
		case len(e.ch.Ops) == 1 && len(d) == 1 && d[0].To == "":
			e.ch.Summary = fmt.Sprintf("Cleared %s of “%s”", d[0].Column, d[0].Row)
		case len(e.ch.Ops) == 1 && len(d) == 1:
			e.ch.Summary = fmt.Sprintf("Set %s of “%s” to %s", d[0].Column, d[0].Row, domain.Truncate(d[0].To, 60))
		case len(e.ch.Ops) == 1 && len(d) == 0:
			e.ch.Summary = fmt.Sprintf("Moved “%s”", rowLabel(e.t.C.Columns, e.rows[0]))
		case len(e.ch.Ops) == 1:
			e.ch.Summary = fmt.Sprintf("Changed %s of “%s”", plural(len(e.ch.Ops[0].After), "field"), d[0].Row)
		default:
			e.ch.Summary = "Changed " + plural(len(e.ch.Ops), "row")
		}
		return nil
	})
}

// DeleteRows deletes rows, all or none. They can come back with Undo.
func (s *Service) DeleteRows(ctx context.Context, pageID, ref string, ids []string, by Actor) (domain.PageDataEvent, error) {
	if len(ids) == 0 {
		return domain.PageDataEvent{}, invalid("give the ids of the rows to delete")
	}
	if len(ids) > MaxRows {
		return domain.PageDataEvent{}, invalid("at most %d rows at a time", MaxRows)
	}
	return s.change(ctx, pageID, ref, by, func(e *edit) error {
		e.ch.Kind = domain.ChangeDelete
		label := ""
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			r, err := e.t.Row(id)
			if errors.Is(err, store.ErrNotFound) {
				return e.noRow(id)
			}
			if err != nil {
				return err
			}
			if r.Deleted {
				continue // gone already
			}
			label = rowLabel(e.t.C.Columns, r)
			if err := e.remove(r); err != nil {
				return err
			}
		}
		e.ch.Summary = "Deleted " + plural(len(e.ch.Ops), "row")
		if len(e.ch.Ops) == 1 {
			e.ch.Summary = fmt.Sprintf("Deleted “%s”", label)
		}
		return nil
	})
}

// DropCollection deletes a whole collection. Undo brings it back.
func (s *Service) DropCollection(ctx context.Context, pageID, ref string, by Actor) (domain.PageDataEvent, error) {
	return s.change(ctx, pageID, ref, by, func(e *edit) error {
		e.ch.Kind = domain.ChangeDrop
		e.ch.Summary = fmt.Sprintf("Deleted the table with %s", plural(e.t.C.RowCount, "row"))
		e.t.C.Deleted = true
		e.did(domain.ChangeOp{Op: "drop"})
		return nil
	})
}

// --- the machinery of one change ---

type edit struct {
	t       *store.CollectionTx
	ch      *domain.CollectionChange
	by      Actor
	now     time.Time
	loc     *time.Location
	rows    []domain.CollectionRow // changed rows, as they are now
	removed []string
	reload  bool
	grew    bool
}

func (e *edit) did(op domain.ChangeOp, rows ...domain.CollectionRow) {
	e.ch.Ops = append(e.ch.Ops, op)
	e.rows = append(e.rows, rows...)
	if op.Row != "" {
		e.ch.Rows++
	}
	e.grew = e.grew || op.Op != "delete"
}

func (e *edit) detail(rowID, label string, col domain.Column, from, to any) {
	if len(e.ch.Details) < detailsKept {
		e.ch.Details = append(e.ch.Details, domain.ChangeDetail{RowID: rowID, Row: label, Column: col.Name,
			From: domain.Truncate(cellText(col, from), 200), To: domain.Truncate(cellText(col, to), 200)})
	}
}

func (e *edit) noRow(id string) error {
	return invalid("there is no row %q in %q (data_query shows the rows with their ids)", domain.Truncate(id, 40), e.t.C.Name)
}

func (e *edit) row(id string) (domain.CollectionRow, error) {
	r, err := e.t.Row(id)
	if errors.Is(err, store.ErrNotFound) {
		return r, e.noRow(id)
	}
	if err == nil && r.Deleted {
		return r, fmt.Errorf("%w: the row “%s” was deleted", ErrRowGone, rowLabel(e.t.C.Columns, r))
	}
	return r, err
}

// ErrRowGone is returned for an edit of a row that was deleted meanwhile.
var ErrRowGone = errors.New("the row is gone")

// apply writes cells and position into a row and counts its version up.
func (e *edit) apply(r *domain.CollectionRow, cells map[string]any, pos *float64) {
	r.Version++
	for id, v := range cells {
		if v == nil {
			delete(r.Cells, id)
		} else {
			r.Cells[id] = v
		}
		r.CellVersions[id] = r.Version
	}
	if pos != nil {
		r.Position = *pos
	}
	r.UpdatedAt, r.UpdatedBy = e.now, e.by.Author
}

func (e *edit) remove(r domain.CollectionRow) error {
	r.Deleted = true
	r.Version++
	r.UpdatedAt, r.UpdatedBy = e.now, e.by.Author
	if err := e.t.Save(r); err != nil {
		return err
	}
	e.removed = append(e.removed, r.ID)
	e.did(domain.ChangeOp{Op: "delete", Row: r.ID, Before: r.Cells})
	return nil
}

// place finds a position behind the row after, in front of the row before,
// or (both "") at the top. all is every other row in order.
func (e *edit) place(all *[]domain.CollectionRow, after, before string) (float64, error) {
	i := 0
	if ref := after + before; ref != "" {
		at := slices.IndexFunc(*all, func(r domain.CollectionRow) bool { return r.ID == ref })
		if at < 0 {
			return 0, e.noRow(ref)
		}
		i = at
		if after != "" {
			i = at + 1
		}
	}
	rows := *all
	for range 2 {
		switch {
		case len(rows) == 0:
			return 1, nil
		case i == 0:
			return rows[0].Position - 1, nil
		case i == len(rows):
			return rows[i-1].Position + 1, nil
		}
		lo, hi := rows[i-1].Position, rows[i].Position
		if mid := lo + (hi-lo)/2; hi-lo > 1e-6 && mid > lo && mid < hi {
			return mid, nil
		}
		// No room left between the two: number all rows again.
		for k := range rows {
			rows[k].Position = float64(k+1) * 2
			if err := e.t.Save(rows[k]); err != nil {
				return 0, err
			}
		}
		e.reload = true
	}
	return 0, errors.New("pages: no position for the row")
}

// change runs one change: a transaction, then the event, the hooks and the
// card. fn does its work through e; no op means nothing changed.
func (s *Service) change(ctx context.Context, pageID, ref string, by Actor, fn func(e *edit) error) (domain.PageDataEvent, error) {
	return s.changeAny(ctx, pageID, ref, by, false, fn)
}

func (s *Service) changeAny(ctx context.Context, pageID, ref string, by Actor, deletedToo bool, fn func(e *edit) error) (domain.PageDataEvent, error) {
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	loc := s.loc(ctx)
	var e *edit
	c, ch, err := s.Store.ChangeCollection(ctx, pageID, ref, func(t *store.CollectionTx) (*domain.CollectionChange, error) {
		if t.C.Deleted && !deletedToo {
			return nil, fmt.Errorf("%w: %q was deleted (data_undo brings it back)", ErrNoData, t.C.Name)
		}
		e = &edit{t: t, by: by, now: domain.Now(), loc: loc, ch: &domain.CollectionChange{Author: by.Author, Via: by.Via}}
		if err := fn(e); err != nil {
			return nil, err
		}
		if len(e.ch.Ops) == 0 {
			return nil, nil
		}
		if e.grew {
			if n, err := t.Size(); err != nil {
				return nil, err
			} else if n > MaxData {
				return nil, invalid("this table is full: it holds at most %d MB", MaxData>>20)
			}
		}
		return e.ch, nil
	})
	if err != nil {
		return domain.PageDataEvent{}, s.missing(ctx, pageID, ref, err)
	}
	if ch == nil {
		// Nothing changed (the same values, or a repeated request).
		return domain.PageDataEvent{PageID: c.PageID, BotID: c.BotID, Collection: c, Rows: e.rows}, nil
	}
	return s.dataChanged(ctx, c, ch, e.rows, e.removed, e.reload, by), nil
}

// dataChanged tells everyone about a stored change. Callers hold dataMu, so
// events go out in the order of the revs.
func (s *Service) dataChanged(ctx context.Context, c domain.Collection, ch *domain.CollectionChange, rows []domain.CollectionRow, removed []string, reload bool, by Actor) domain.PageDataEvent {
	ev := domain.PageDataEvent{PageID: c.PageID, BotID: c.BotID, Collection: c, Change: ch, Rows: rows, Removed: removed, Reload: reload}
	pub := ev
	if len(rows) > eventRows || reload {
		pub.Rows, pub.Removed, pub.Reload = nil, nil, true
	}
	if s.Bus != nil {
		s.Bus.Publish(events.TypePageData, pub)
	}
	for _, fn := range s.dataHooks {
		fn(ctx, ev)
	}
	if by.TurnID != "" && s.Writer != nil {
		if p, err := s.Store.Page(ctx, c.PageID); err == nil {
			s.card(ctx, Summary(p), "updated", by.TurnID, by.ThreadID)
		}
	}
	return ev
}

// --- columns ---

// ColumnChange changes one column.
type ColumnChange struct {
	Column        string               `json:"column"`
	Name          string               `json:"name"`
	Type          string               `json:"type"`
	Unit          *string              `json:"unit"`
	AddOptions    []domain.OptionInput `json:"addOptions"`
	RenameOptions map[string]string    `json:"renameOptions"`
	DeleteOptions []string             `json:"deleteOptions"`
}

// ColumnsInput changes the columns of a collection, all or nothing.
type ColumnsInput struct {
	Add     []ColumnInput  `json:"add"`
	Change  []ColumnChange `json:"change"`
	Delete  []string       `json:"delete"`
	Restore []string       `json:"restore"`
	// Order lists columns from the left; the rest follow as they are.
	Order []string `json:"order"`
	Title string   `json:"title"`
}

// ChangeColumns changes columns without losing cells: names and choices
// have ids, a deleted column keeps its cells, and a type changes only when
// every value fits the new type.
func (s *Service) ChangeColumns(ctx context.Context, pageID, ref string, in ColumnsInput, by Actor) (domain.PageDataEvent, error) {
	return s.change(ctx, pageID, ref, by, func(e *edit) error {
		e.ch.Kind = domain.ChangeColumns
		cols := cloneColumns(e.t.C.Columns)
		op := domain.ChangeOp{Op: "columns", ColumnsBefore: e.t.C.Columns, TitleBefore: e.t.C.Title}
		var did []string
		index := func(ref string) (int, error) {
			c, err := findColumn(cols, ref)
			return slices.IndexFunc(cols, func(x domain.Column) bool { return x.ID == c.ID }), err
		}
		for _, name := range in.Restore {
			i := slices.IndexFunc(cols, func(c domain.Column) bool { return c.Deleted && (foldName(c.Name) == foldName(name) || c.ID == name) })
			if i < 0 {
				return invalid("there is no deleted column %q", name)
			}
			if slices.ContainsFunc(cols, func(c domain.Column) bool { return !c.Deleted && foldName(c.Name) == foldName(cols[i].Name) }) {
				return invalid("there is a column %q now; rename it first", cols[i].Name)
			}
			cols[i].Deleted = false
			did = append(did, "brought back the column "+cols[i].Name)
		}
		for _, cc := range in.Change {
			i, err := index(cc.Column)
			if err != nil {
				return err
			}
			c := &cols[i]
			if cc.Name != "" && cc.Name != c.Name {
				name, err := checkColumnName(cc.Name)
				if err != nil {
					return err
				}
				for j, o := range cols {
					if j != i && !o.Deleted && foldName(o.Name) == foldName(name) {
						return invalid("there is already a column %q", o.Name)
					}
				}
				did = append(did, fmt.Sprintf("renamed the column %s to %s", c.Name, name))
				if !slices.Contains(c.Was, c.Name) {
					c.Was = append(c.Was, c.Name)
				}
				c.Name = name
			}
			if cc.Unit != nil {
				c.Unit = domain.Truncate(strings.TrimSpace(*cc.Unit), 12)
			}
			if cc.Type != "" && cc.Type != c.Type {
				if err := e.convert(c, cc); err != nil {
					return err
				}
				did = append(did, fmt.Sprintf("made %s a %s column", c.Name, c.Type))
			}
			if len(cc.AddOptions)+len(cc.RenameOptions)+len(cc.DeleteOptions) > 0 {
				if c.Type != domain.ColChoice {
					return invalid("only a choice column has choices (%q is %s)", c.Name, c.Type)
				}
				if err := changeOptions(c, cc); err != nil {
					return err
				}
				did = append(did, "changed the choices of "+c.Name)
			}
		}
		for _, name := range in.Delete {
			i, err := index(name)
			if err != nil {
				return err
			}
			cols[i].Deleted = true
			did = append(did, "deleted the column "+cols[i].Name)
		}
		for _, ci := range in.Add {
			c, err := newColumn(ci, cols)
			if err != nil {
				return err
			}
			at := len(cols)
			if ci.After != "" {
				if at, err = index(ci.After); err != nil {
					return err
				}
				at++
			}
			cols = slices.Insert(cols, at, c)
			did = append(did, "added the column "+c.Name)
		}
		if len(in.Order) > 0 {
			var front []domain.Column
			for _, name := range in.Order {
				i, err := index(name)
				if err != nil {
					return err
				}
				front = append(front, cols[i])
				cols = slices.Delete(cols, i, i+1)
			}
			cols = append(front, cols...)
			did = append(did, "changed the order of the columns")
		}
		if len(liveColumns(cols)) == 0 {
			return invalid("a table needs at least one column")
		}
		if t := strings.TrimSpace(in.Title); t != "" && t != e.t.C.Title {
			t, err := checkTitle(t)
			if err != nil {
				return err
			}
			e.t.C.Title = t
			did = append(did, "renamed the table to "+t)
		}
		if reflect.DeepEqual(toMap(cols), toMap(e.t.C.Columns)) && op.TitleBefore == e.t.C.Title {
			return nil
		}
		e.t.C.Columns = cols
		op.ColumnsAfter, op.TitleAfter = cols, e.t.C.Title
		// First, so that an undo puts the columns back last.
		e.ch.Ops = append([]domain.ChangeOp{op}, e.ch.Ops...)
		if len(did) == 0 {
			did = []string{"changed a column"}
		}
		sum := strings.Join(did, ", ")
		e.ch.Summary = domain.Truncate(strings.ToUpper(sum[:1])+sum[1:], 200)
		return nil
	})
}

func toMap(v any) (out any) {
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &out)
	return out
}

func changeOptions(c *domain.Column, cc ColumnChange) error {
	find := func(name string) (int, error) {
		i := slices.IndexFunc(c.Options, func(o domain.ColumnOption) bool {
			return !o.Deleted && (foldName(o.Name) == foldName(name) || o.ID == name)
		})
		if i < 0 {
			return i, invalid("%q has no choice %q; the choices are %s", c.Name, name, optionNames(*c))
		}
		return i, nil
	}
	for _, old := range sortedKeys(cc.RenameOptions) {
		i, err := find(old)
		if err != nil {
			return err
		}
		name := strings.Join(strings.Fields(cc.RenameOptions[old]), " ")
		if name == "" {
			return invalid("a choice needs a name")
		}
		if j, err := find(name); err == nil && j != i {
			return invalid("%q already has the choice %q", c.Name, name)
		}
		c.Options[i].Name = domain.Truncate(name, optionNameRunes)
	}
	for _, name := range cc.DeleteOptions {
		i, err := find(name)
		if err != nil {
			return err
		}
		c.Options[i].Deleted = true
	}
	return addOptions(c, cc.AddOptions)
}

// convert changes a column's type together with its cells. When a value
// does not fit, nothing changes.
func (e *edit) convert(c *domain.Column, cc ColumnChange) error {
	to, err := checkColumnType(cc.Type)
	if err != nil {
		return err
	}
	rows, err := e.t.Rows()
	if err != nil {
		return err
	}
	old := *c
	c.Type = to
	if to == domain.ColChoice {
		if err := addOptions(c, cc.AddOptions); err != nil {
			return err
		}
		for _, r := range rows {
			if t := cellText(old, r.Cells[old.ID]); t != "" {
				if err := addOptions(c, []domain.OptionInput{{Name: t}}); err != nil {
					return invalid("%q cannot become a choice column (%s). Its data was not changed", old.Name, strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": "))
				}
			}
		}
	}
	var bad []string
	for _, r := range rows {
		v := r.Cells[old.ID]
		if v == nil {
			continue
		}
		nv, err := parseCell(*c, cellText(old, v), e.loc)
		if err != nil || nv == nil && old.Type != domain.ColCheckbox {
			if len(bad) < 3 {
				bad = append(bad, fmt.Sprintf("%q", domain.Truncate(cellText(old, v), 40)))
			}
			continue
		}
		if nv == v {
			continue
		}
		op := domain.ChangeOp{Op: "cells", Row: r.ID, Before: map[string]any{c.ID: v}, After: map[string]any{c.ID: nv}}
		e.apply(&r, op.After, nil)
		if err := e.t.Save(r); err != nil {
			return err
		}
		e.did(op, r)
	}
	if len(bad) > 0 {
		return invalid("%q cannot become a %s column: some values do not fit, like %s. Nothing was changed. Add a new column instead, or correct these values first", old.Name, to, strings.Join(bad, ", "))
	}
	return nil
}

// --- undo ---

// Undo takes a change back ("" = the user's last one). Cells that changed
// again since then keep their newer value. Undoing an undo does the change
// again. It returns the event and how many values stayed as they are.
func (s *Service) Undo(ctx context.Context, pageID, ref, changeID string, by Actor) (domain.PageDataEvent, int, error) {
	kept := 0
	ev, err := s.changeAny(ctx, pageID, ref, by, true, func(e *edit) error {
		var c domain.CollectionChange
		var err error
		if changeID == "" {
			c, err = e.t.LastUserChange()
		} else {
			c, err = e.t.Change(changeID)
		}
		if errors.Is(err, store.ErrNotFound) {
			return invalid("there is nothing to undo (the last %d changes are kept)", store.CollectionChangesKept)
		}
		if err != nil {
			return err
		}
		if c.UndoneBy != nil {
			return invalid("this change was already undone")
		}
		if c.Kind == domain.ChangeCreate {
			return invalid("making the table cannot be undone; delete the table instead")
		}
		if e.t.C.Deleted && c.Kind != domain.ChangeDrop {
			return invalid("the table was deleted; bring it back first")
		}
		e.ch.Kind, e.ch.UndoOf = domain.ChangeUndo, &c.ID
		e.ch.Summary = "Undid: " + strings.TrimPrefix(c.Summary, "Undid: ")
		if c.UndoOf != nil {
			e.ch.Summary = "Did again: " + strings.TrimPrefix(c.Summary, "Undid: ")
		}
		for i := len(c.Ops) - 1; i >= 0; i-- {
			n, err := e.revert(c.Ops[i])
			if err != nil {
				return err
			}
			kept += n
		}
		if len(e.ch.Ops) == 0 {
			return invalid("it changed again since then, so there is nothing left to undo")
		}
		return nil
	})
	return ev, kept, err
}

// revert takes one op back and returns how many values it left alone.
func (e *edit) revert(op domain.ChangeOp) (kept int, err error) {
	switch op.Op {
	case "drop":
		e.t.C.Deleted = false
		e.reload = true
		e.did(domain.ChangeOp{Op: "undrop"})
		return 0, nil
	case "undrop":
		e.t.C.Deleted = true
		e.did(domain.ChangeOp{Op: "drop"})
		return 0, nil
	case "columns":
		if !reflect.DeepEqual(toMap(e.t.C.Columns), toMap(op.ColumnsAfter)) || e.t.C.Title != op.TitleAfter {
			return 0, invalid("the columns changed again since then; undo the newer change first")
		}
		e.t.C.Columns, e.t.C.Title = op.ColumnsBefore, op.TitleBefore
		e.did(domain.ChangeOp{Op: "columns", ColumnsBefore: op.ColumnsAfter, ColumnsAfter: op.ColumnsBefore, TitleBefore: op.TitleAfter, TitleAfter: op.TitleBefore})
		return 0, nil
	}
	r, err := e.t.Row(op.Row)
	if errors.Is(err, store.ErrNotFound) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	switch op.Op {
	case "add", "restore":
		if r.Deleted {
			return 0, nil
		}
		return 0, e.remove(r)
	case "delete":
		if !r.Deleted {
			return 0, nil
		}
		r.Deleted = false
		r.Version++
		r.UpdatedAt, r.UpdatedBy = e.now, e.by.Author
		if err := e.t.Save(r); err != nil {
			return 0, err
		}
		e.did(domain.ChangeOp{Op: "restore", Row: r.ID, After: r.Cells}, r)
		return 0, nil
	case "cells":
		if r.Deleted {
			return len(op.After), nil
		}
		label := rowLabel(e.t.C.Columns, r)
		back := domain.ChangeOp{Op: "cells", Row: r.ID, Before: map[string]any{}, After: map[string]any{}}
		for id, after := range op.After {
			if r.Cells[id] != after {
				kept++
				continue
			}
			back.Before[id], back.After[id] = after, op.Before[id]
			if i := slices.IndexFunc(e.t.C.Columns, func(c domain.Column) bool { return c.ID == id }); i >= 0 {
				e.detail(r.ID, label, e.t.C.Columns[i], after, op.Before[id])
			}
		}
		if op.PosAfter != nil && r.Position == *op.PosAfter {
			back.PosBefore, back.PosAfter = op.PosAfter, op.PosBefore
		}
		if len(back.After) == 0 && back.PosAfter == nil {
			return kept, nil
		}
		e.apply(&r, back.After, back.PosAfter)
		if err := e.t.Save(r); err != nil {
			return kept, err
		}
		e.did(back, r)
	}
	return kept, nil
}

// --- reading ---

// Query selects rows.
type Query struct {
	Where  []string // each line must match
	Search string   // words in any cell
	Sort   string   // "Value desc, Name"
	Limit  int      // 0 = all
	Offset int
	// GroupBy and Sum give totals over all matches instead of a page of rows.
	GroupBy, Sum string
}

// Group is one line of a grouped query.
type Group struct {
	Value string
	Count int
	Sum   float64
}

// QueryResult is a page of rows, in order.
type QueryResult struct {
	Collection domain.Collection
	Rows       []domain.CollectionRow
	Total      int
	Groups     []Group
}

// QueryRows runs a query over a collection.
func (s *Service) QueryRows(ctx context.Context, pageID, ref string, q Query) (QueryResult, error) {
	var out QueryResult
	c, rows, err := s.Store.CollectionRows(ctx, pageID, ref)
	if err != nil {
		return out, s.missing(ctx, pageID, ref, err)
	}
	out.Collection = c
	today := time.Now().In(s.loc(ctx))
	var conds []condition
	for _, w := range q.Where {
		if strings.TrimSpace(w) == "" {
			continue
		}
		cond, err := parseCondition(c.Columns, w, today)
		if err != nil {
			return out, err
		}
		conds = append(conds, cond)
	}
	keys, err := parseSort(c.Columns, q.Sort)
	if err != nil {
		return out, err
	}
	words := strings.Fields(strings.ToLower(q.Search))
	live := liveColumns(c.Columns)
	rows = slices.DeleteFunc(rows, func(r domain.CollectionRow) bool {
		for _, cond := range conds {
			if !cond.match(r) {
				return true
			}
		}
		if len(words) == 0 {
			return false
		}
		var b strings.Builder
		for _, col := range live {
			b.WriteString(strings.ToLower(cellText(col, r.Cells[col.ID])))
			b.WriteByte('\n')
		}
		return slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(b.String(), w) })
	})
	out.Total = len(rows)
	if q.GroupBy != "" {
		out.Groups, err = groupRows(c.Columns, rows, q.GroupBy, q.Sum)
		return out, err
	}
	sortRows(rows, keys)
	rows = rows[min(max(q.Offset, 0), len(rows)):]
	if q.Limit > 0 && len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	out.Rows = rows
	return out, nil
}

func groupRows(cols []domain.Column, rows []domain.CollectionRow, by, sum string) ([]Group, error) {
	col, err := findColumn(cols, by)
	if err != nil {
		return nil, err
	}
	var total domain.Column
	if sum != "" {
		if total, err = findColumn(cols, sum); err != nil {
			return nil, err
		}
		if total.Type != domain.ColNumber {
			return nil, invalid("%q is not a number column, so it has no sum", total.Name)
		}
	}
	sortRows(rows, []sortKey{{col: col}})
	at := map[string]int{}
	var out []Group
	for _, r := range rows {
		v := cellText(col, r.Cells[col.ID])
		i, ok := at[v]
		if !ok {
			i = len(out)
			at[v] = i
			out = append(out, Group{Value: v})
		}
		out[i].Count++
		if f, ok := r.Cells[total.ID].(float64); ok && sum != "" {
			out[i].Sum += f
		}
	}
	return out, nil
}

// Changes lists the history of a collection, newest first, with the changed
// cells as text.
func (s *Service) Changes(ctx context.Context, pageID, ref string, f store.ChangeFilter) (domain.Collection, []domain.CollectionChange, error) {
	c, err := s.Store.Collection(ctx, pageID, ref)
	if err != nil {
		return c, nil, s.missing(ctx, pageID, ref, err)
	}
	chs, err := s.Store.CollectionChanges(ctx, c.ID, f)
	if err != nil {
		return c, nil, err
	}
	for i := range chs {
		s.fillDetails(ctx, c, &chs[i])
	}
	return c, chs, nil
}

// fillDetails lists the cells a stored change touched.
func (s *Service) fillDetails(ctx context.Context, c domain.Collection, ch *domain.CollectionChange) {
	cols := map[string]domain.Column{}
	for _, col := range c.Columns {
		cols[col.ID] = col
	}
	for _, op := range ch.Ops {
		if op.Op != "cells" {
			continue
		}
		label := ""
		for _, id := range sortedKeys(op.After) {
			if len(ch.Details) >= detailsKept {
				return
			}
			if label == "" {
				label = s.labelOf(ctx, c, op.Row)
			}
			col := cols[id]
			ch.Details = append(ch.Details, domain.ChangeDetail{RowID: op.Row, Row: label, Column: col.Name,
				From: domain.Truncate(cellText(col, op.Before[id]), 200), To: domain.Truncate(cellText(col, op.After[id]), 200)})
		}
	}
}

func (s *Service) labelOf(ctx context.Context, c domain.Collection, rowID string) string {
	r, err := s.Store.CollectionRow(ctx, c.ID, rowID)
	if err != nil {
		return "a row"
	}
	return rowLabel(c.Columns, r)
}
