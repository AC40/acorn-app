package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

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
	case domain.OpDrop:
		e.t.C.Deleted = false
		e.reload = true
		e.did(domain.ChangeOp{Op: domain.OpUndrop})
		return 0, nil
	case domain.OpUndrop:
		e.t.C.Deleted = true
		e.did(domain.ChangeOp{Op: domain.OpDrop})
		return 0, nil
	case domain.OpColumns:
		if !sameColumns(e.t.C.Columns, op.ColumnsAfter) || e.t.C.Title != op.TitleAfter {
			return 0, invalid("the columns changed again since then; undo the newer change first")
		}
		e.t.C.Columns, e.t.C.Title = op.ColumnsBefore, op.TitleBefore
		e.did(domain.ChangeOp{Op: domain.OpColumns, ColumnsBefore: op.ColumnsAfter, ColumnsAfter: op.ColumnsBefore, TitleBefore: op.TitleAfter, TitleAfter: op.TitleBefore})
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
	case domain.OpAdd, domain.OpRestore:
		if r.Deleted {
			return 0, nil
		}
		return 0, e.remove(r)
	case domain.OpDelete:
		if !r.Deleted {
			return 0, nil
		}
		r.Deleted = false
		r.Version++
		r.UpdatedAt, r.UpdatedBy = e.now, e.by.Author
		if err := e.t.Save(r); err != nil {
			return 0, err
		}
		e.did(domain.ChangeOp{Op: domain.OpRestore, Row: r.ID, After: r.Cells}, r)
		return 0, nil
	case domain.OpCells:
		if r.Deleted {
			return len(op.After), nil
		}
		label := rowLabel(e.t.C.Columns, r)
		back := domain.ChangeOp{Op: domain.OpCells, Row: r.ID, Before: map[string]any{}, After: map[string]any{}}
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
		return kept, nil
	}
	return 0, fmt.Errorf("pages: cannot take back %q", op.Op)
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
		if op.Op != domain.OpCells {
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
			ch.Details = append(ch.Details, newDetail(op.Row, label, cols[id], op.Before[id], op.After[id]))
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
