package pages

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
)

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
	col, err := FindColumn(cols, by)
	if err != nil {
		return nil, err
	}
	var total domain.Column
	if sum != "" {
		if total, err = FindColumn(cols, sum); err != nil {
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

// A filter is one line: `<column> <operator> <value>`. The apps read the
// same lines in the blocks of a page (AcornKit, DataQuery.swift): change
// both together. docs/PROTOCOL.md describes them.
//
//	Stage is Open | Won        Value >= 1000        Due before today+7
//	Name contains acme         Owner is empty       Done is not checked

type condition struct {
	col    domain.Column
	op     string
	values []string
}

// Longer operators come first, so "is not" is not read as "is".
var filterOps = []string{"does not contain", "is not checked", "is not empty", "on or before", "on or after", "is checked", "is empty",
	"contains", "is not", "before", "after", ">=", "<=", "!=", ">", "<", "=", "is"}

var reToday = regexp.MustCompile(`^today(?:\s*([+-])\s*(\d{1,4}))?$`)

func parseCondition(cols []domain.Column, line string, today time.Time) (condition, error) {
	var c condition
	line = strings.TrimSpace(line)
	// The longest column name that starts the line and is followed by an operator.
	var names []string
	for _, col := range cols {
		names = append(append(names, col.Name), col.Was...)
	}
	slices.SortStableFunc(names, func(a, b string) int { return utf8.RuneCountInString(b) - utf8.RuneCountInString(a) })
	for _, n := range names {
		rest, ok := cutPrefixFold(line, n)
		if !ok {
			continue
		}
		spaced := strings.HasPrefix(rest, " ")
		rest = strings.TrimSpace(rest)
		for _, op := range filterOps {
			after, ok := cutPrefixFold(rest, op)
			symbol := strings.ContainsAny(op[:1], "><=!")
			if !ok || !symbol && (!spaced || after != "" && after[0] != ' ') {
				continue
			}
			col, err := FindColumn(cols, n)
			if err != nil {
				return c, err
			}
			c.col, c.op = col, op
			return c, c.setValue(strings.TrimSpace(after), today)
		}
	}
	return c, invalid("the filter %q is not understood. Write <column> <operator> <value>, like \"Stage is Open\", \"Value >= 1000\", \"Due before today+7\", \"Owner is empty\". The columns are: %s", domain.Truncate(line, 80), columnNames(cols))
}

// cutPrefixFold is strings.CutPrefix that does not look at upper and lower
// case. It goes letter by letter, because some letters have more or fewer
// bytes in lower case.
func cutPrefixFold(s, prefix string) (string, bool) {
	for _, p := range prefix {
		r, n := utf8.DecodeRuneInString(s)
		if n == 0 || unicode.ToLower(r) != unicode.ToLower(p) {
			return s, false
		}
		s = s[n:]
	}
	return s, true
}

func (c *condition) setValue(value string, today time.Time) error {
	switch c.op {
	case "is empty", "is not empty", "is checked", "is not checked":
		if value != "" {
			return invalid("the filter on %q has text after %q", c.col.Name, c.op)
		}
		return nil
	case "=":
		c.op = "is"
	case "!=":
		c.op = "is not"
	case "before":
		c.op = "<"
	case "after":
		c.op = ">"
	case "on or before":
		c.op = "<="
	case "on or after":
		c.op = ">="
	}
	if value == "" {
		return invalid("the filter on %q has no value", c.col.Name)
	}
	parts := []string{value}
	if c.op == "is" || c.op == "is not" {
		parts = strings.Split(value, "|")
	}
	for _, p := range parts {
		p = strings.Trim(strings.TrimSpace(p), `"`)
		if c.col.Type == domain.ColDate {
			if m := reToday.FindStringSubmatch(strings.ToLower(p)); m != nil {
				n, _ := strconv.Atoi(m[2])
				if m[1] == "-" {
					n = -n
				}
				p = today.AddDate(0, 0, n).Format(dayLayout)
			} else {
				// As cells store it, so that the two compare.
				v, err := parseCell(c.col, p, today.Location())
				day, ok := v.(string)
				if err != nil || !ok {
					return invalid("the filter on %q needs a date like 2026-12-22, today or today+7", c.col.Name)
				}
				p = day
			}
		}
		if strings.ContainsAny(c.op, "<>") {
			switch c.col.Type {
			case domain.ColNumber:
				if _, err := strconv.ParseFloat(p, 64); err != nil {
					return invalid("the filter on %q needs a number", c.col.Name)
				}
			case domain.ColDate:
			default:
				return invalid("%s compares numbers and dates; %q is a %s column", c.op, c.col.Name, c.col.Type)
			}
		}
		c.values = append(c.values, p)
	}
	return nil
}

func (c condition) match(r domain.CollectionRow) bool {
	v := r.Cells[c.col.ID]
	text := cellText(c.col, v)
	one := func(want string) bool {
		switch c.col.Type {
		case domain.ColNumber:
			f, err := strconv.ParseFloat(want, 64)
			return err == nil && v == f
		case domain.ColDate:
			// A day matches every time on that day.
			return text != "" && strings.HasPrefix(text, want)
		case domain.ColCheckbox:
			w, err := parseCell(c.col, want, time.UTC)
			return err == nil && w == v
		}
		return foldName(text) == foldName(want)
	}
	switch c.op {
	case "is empty":
		return v == nil
	case "is not empty":
		return v != nil
	case "is checked":
		return v == true
	case "is not checked":
		return v != true
	case "is":
		return slices.ContainsFunc(c.values, one)
	case "is not":
		return !slices.ContainsFunc(c.values, one)
	case "contains":
		return strings.Contains(strings.ToLower(text), strings.ToLower(c.values[0]))
	case "does not contain":
		return !strings.Contains(strings.ToLower(text), strings.ToLower(c.values[0]))
	}
	if v == nil {
		return false
	}
	var d int
	if c.col.Type == domain.ColNumber {
		n, _ := v.(float64)
		w, _ := strconv.ParseFloat(c.values[0], 64)
		d = cmp.Compare(n, w)
	} else {
		w := c.values[0]
		// Against a day, only the day of a date with a time counts.
		if len(w) == len(dayLayout) && len(text) > len(w) {
			text = text[:len(w)]
		}
		d = cmp.Compare(text, w)
	}
	switch c.op {
	case "<":
		return d < 0
	case "<=":
		return d <= 0
	case ">":
		return d > 0
	}
	return d >= 0
}

type sortKey struct {
	col  domain.Column
	desc bool
}

// parseSort reads "Value desc, Name".
func parseSort(cols []domain.Column, s string) ([]sortKey, error) {
	var out []sortKey
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k := sortKey{}
		name := p
		if i := strings.LastIndex(p, " "); i > 0 {
			switch strings.ToLower(p[i+1:]) {
			case "desc", "descending":
				k.desc, name = true, p[:i]
			case "asc", "ascending":
				name = p[:i]
			}
		}
		col, err := FindColumn(cols, name)
		if err != nil {
			return nil, err
		}
		k.col = col
		out = append(out, k)
	}
	return out, nil
}

// compareCells orders two values of a column. Choices go in the order of
// the options.
func compareCells(c domain.Column, a, b any) int {
	switch c.Type {
	case domain.ColNumber:
		x, _ := a.(float64)
		y, _ := b.(float64)
		return cmp.Compare(x, y)
	case domain.ColChoice:
		at := func(v any) int {
			return slices.IndexFunc(c.Options, func(o domain.ColumnOption) bool { return o.ID == v })
		}
		return cmp.Compare(at(a), at(b))
	case domain.ColDate:
		return cmp.Compare(plainValue(a), plainValue(b))
	}
	return cmp.Compare(strings.ToLower(cellText(c, a)), strings.ToLower(cellText(c, b)))
}

func sortRows(rows []domain.CollectionRow, keys []sortKey) {
	slices.SortStableFunc(rows, func(a, b domain.CollectionRow) int {
		for _, k := range keys {
			x, y := a.Cells[k.col.ID], b.Cells[k.col.ID]
			switch {
			case x == nil && y == nil:
				continue
			case x == nil:
				return 1 // empty cells last, in both directions
			case y == nil:
				return -1
			}
			if d := compareCells(k.col, x, y); d != 0 {
				if k.desc {
					return -d
				}
				return d
			}
		}
		return 0 // stable: the manual order
	})
}
