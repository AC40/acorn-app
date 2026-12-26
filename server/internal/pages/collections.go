package pages

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
	loc, size := s.loc(ctx), 0
	var rows []domain.CollectionRow
	for i, r := range in.Rows {
		cells, err := s.cells(cols, r, loc)
		if err != nil {
			return none, inRow(i+1, err)
		}
		row := newRow(shortID("r"), cells, float64(i+1), by, now)
		if size += len(domain.MustJSON(row.Cells)); size > MaxData {
			return none, errFull
		}
		rows = append(rows, row)
		ch.Ops = append(ch.Ops, domain.ChangeOp{Op: domain.OpAdd, Row: row.ID, After: row.Cells})
	}
	c, err = s.Store.CreateCollection(ctx, c, rows, ch)
	if err != nil {
		return none, err
	}
	return s.dataChanged(ctx, c, ch, rows, nil, false, by), nil
}

var errFull = invalid("this table is full: it holds at most %d MB", MaxData>>20)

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
		c, err := FindColumn(cols, k)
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
		label := ""
		for i, a := range in {
			if a.ID == "" {
				a.ID = shortID("r")
			} else if !rowIDRe.MatchString(a.ID) {
				return invalid("the row id %q is not valid", domain.Truncate(a.ID, 40))
			}
			old, err := e.t.Row(a.ID)
			if err == nil {
				if !old.Deleted {
					e.rows = append(e.rows, old) // the same request again
				}
				continue
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			cells, err := s.cells(e.t.C.Columns, a.Cells, e.loc)
			if err != nil {
				if len(in) > 1 {
					return inRow(i+1, err)
				}
				return err
			}
			at := len(all)
			if a.First || a.After != "" {
				if at, err = e.index(all, a.After, ""); err != nil {
					return err
				}
			}
			pos, err := e.place(all, at)
			if err != nil {
				return err
			}
			r := newRow(a.ID, cells, pos, by, e.now)
			if err := e.t.Insert(r); err != nil {
				return err
			}
			all = slices.Insert(all, at, r)
			label = rowLabel(e.t.C.Columns, r)
			e.did(domain.ChangeOp{Op: domain.OpAdd, Row: r.ID, After: r.Cells}, r)
		}
		e.ch.Summary = "Added " + plural(len(e.ch.Ops), "row")
		if len(e.ch.Ops) == 1 {
			e.ch.Summary = fmt.Sprintf("Added “%s”", label)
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
		changed := "" // the label of the last changed row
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
			op := domain.ChangeOp{Op: domain.OpCells, Row: r.ID, Before: map[string]any{}, After: map[string]any{}}
			label := rowLabel(e.t.C.Columns, r)
			for _, id := range sortedKeys(cells) {
				v := cells[id]
				if r.Cells[id] == v {
					continue
				}
				col, _ := FindColumn(e.t.C.Columns, id)
				if u.Version > 0 && r.CellVersions[id] > u.Version {
					by, err := e.t.CellAuthor(r.ID, id)
					if errors.Is(err, store.ErrNotFound) {
						by = r.UpdatedBy // the change is no longer kept; the last editor of the row is the best guess
					} else if err != nil {
						return err
					}
					return &Conflict{RowID: r.ID, Row: label, Column: col.Name, Yours: cellText(col, v),
						Current: cellText(col, r.Cells[id]), By: by, Version: r.Version}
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
				at, err := e.index(all, u.After, u.Before)
				if err != nil {
					return err
				}
				pos, err := e.place(all, at)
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
			changed = label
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
			e.ch.Summary = fmt.Sprintf("Moved “%s”", changed)
		case len(e.ch.Ops) == 1:
			e.ch.Summary = fmt.Sprintf("Changed %s of “%s”", plural(len(e.ch.Ops[0].After), "field"), changed)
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
		e.did(domain.ChangeOp{Op: domain.OpDrop})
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
	e.grew = e.grew || op.Op != domain.OpDelete
}

func (e *edit) detail(rowID, label string, col domain.Column, from, to any) {
	if len(e.ch.Details) < detailsKept {
		e.ch.Details = append(e.ch.Details, newDetail(rowID, label, col, from, to))
	}
}

func newDetail(rowID, label string, col domain.Column, from, to any) domain.ChangeDetail {
	return domain.ChangeDetail{RowID: rowID, Row: label, Column: col.Name,
		From: domain.Truncate(cellText(col, from), 200), To: domain.Truncate(cellText(col, to), 200)}
}

func (e *edit) noRow(id string) error {
	return invalid("there is no row %q in %q", domain.Truncate(id, 40), e.t.C.Name).forBot("data_query shows the rows with their ids")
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
	e.did(domain.ChangeOp{Op: domain.OpDelete, Row: r.ID, Before: r.Cells})
	return nil
}

// index is the place in rows behind the row after, in front of the row
// before, or (both "") at the top.
func (e *edit) index(rows []domain.CollectionRow, after, before string) (int, error) {
	ref := cmp.Or(after, before)
	if ref == "" {
		return 0, nil
	}
	i := slices.IndexFunc(rows, func(r domain.CollectionRow) bool { return r.ID == ref })
	if i < 0 {
		return 0, e.noRow(ref)
	}
	if after != "" {
		i++
	}
	return i, nil
}

// place is the position of a row that goes in front of rows[i]. rows is
// every other row in order.
func (e *edit) place(rows []domain.CollectionRow, i int) (float64, error) {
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
	return rows[i].Position - 1, nil
}

// change runs one change: a transaction, then the event and the card. fn does
// its work through e; no op means nothing changed.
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
				return nil, errFull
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
	s.Bus.Publish(events.TypePageData, pub)
	if by.TurnID != "" {
		if p, err := s.Store.Page(ctx, c.PageID); err != nil {
			s.log.Error("pages: card", "page", c.PageID, "err", err)
		} else {
			s.card(ctx, Summary(p), "updated", by.TurnID, by.ThreadID)
		}
	}
	return ev
}
