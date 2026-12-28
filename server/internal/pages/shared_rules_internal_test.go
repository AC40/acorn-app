package pages

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestTheAppAndTheServerReadTablesTheSame(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../apple/AcornKit/Tests/Contract/page-data.json")
	if err != nil {
		t.Fatal(err)
	}
	type query struct {
		Where []string
		Sort  string
		Rows  []string
	}
	type typedCell struct {
		Column, Typed string
		Stored        any
	}
	var shared struct {
		Today                   string
		Columns                 []domain.Column
		Rows                    []domain.CollectionRow
		Queries, RefusedQueries []query
		Cells, RefusedCells     []typedCell
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	today, err := time.Parse(dayLayout, shared.Today)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared.Queries) == 0 || len(shared.RefusedQueries) == 0 || len(shared.Cells) == 0 || len(shared.RefusedCells) == 0 {
		t.Fatal("the shared file has an empty part")
	}
	run := func(q query) ([]string, error) {
		found := slices.Clone(shared.Rows)
		for _, line := range q.Where {
			cond, err := parseCondition(shared.Columns, line, today)
			if err != nil {
				return nil, err
			}
			found = slices.DeleteFunc(found, func(r domain.CollectionRow) bool { return !cond.match(r) })
		}
		keys, err := parseSort(shared.Columns, q.Sort)
		if err != nil {
			return nil, err
		}
		sortRows(found, keys)
		var ids []string
		for _, r := range found {
			ids = append(ids, r.ID)
		}
		return ids, nil
	}
	for _, q := range shared.Queries {
		if ids, err := run(q); err != nil || !slices.Equal(ids, q.Rows) {
			t.Errorf("%v %q: %s, want %s (%v)", q.Where, q.Sort, strings.Join(ids, " "), strings.Join(q.Rows, " "), err)
		}
	}
	for _, q := range shared.RefusedQueries {
		if ids, err := run(q); err == nil {
			t.Errorf("%v %q was taken: %v", q.Where, q.Sort, ids)
		}
	}
	parse := func(column string, v any) (any, error) {
		c, err := FindColumn(shared.Columns, column)
		if err != nil {
			t.Fatal(err)
		}
		return parseCell(c, v, time.UTC)
	}
	for _, c := range shared.Cells {
		for _, v := range []any{c.Typed, c.Stored} {
			if got, err := parse(c.Column, v); err != nil || got != c.Stored {
				t.Errorf("%s %#v: %#v, want %#v (%v)", c.Column, v, got, c.Stored, err)
			}
		}
	}
	for _, c := range shared.RefusedCells {
		if got, err := parse(c.Column, c.Typed); err == nil {
			t.Errorf("%s %q was taken: %#v", c.Column, c.Typed, got)
		}
	}
}
