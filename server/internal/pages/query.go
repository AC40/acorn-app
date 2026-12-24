package pages

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
)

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
	lower := strings.ToLower(line)
	// The longest column name that starts the line and is followed by an operator.
	names := map[string]string{}
	for _, col := range cols {
		names[strings.ToLower(col.Name)] = col.ID
		for _, w := range col.Was {
			if _, taken := names[strings.ToLower(w)]; !taken {
				names[strings.ToLower(w)] = col.ID
			}
		}
	}
	keys := make([]string, 0, len(names))
	for n := range names {
		keys = append(keys, n)
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Or(len(b)-len(a), cmp.Compare(a, b)) })
	for _, n := range keys {
		rest, ok := strings.CutPrefix(lower, n)
		if !ok {
			continue
		}
		spaced := strings.HasPrefix(rest, " ")
		rest = strings.TrimSpace(rest)
		for _, op := range filterOps {
			after, ok := strings.CutPrefix(rest, op)
			symbol := strings.ContainsAny(op[:1], "><=!")
			if !ok || !symbol && (!spaced || after != "" && after[0] != ' ') {
				continue
			}
			col, err := findColumn(cols, names[n])
			if err != nil {
				return c, err
			}
			c.col, c.op = col, op
			value := strings.TrimSpace(line[len(line)-len(after):])
			return c, c.setValue(value, today)
		}
	}
	return c, invalid("the filter %q is not understood. Write <column> <operator> <value>, like \"Stage is Open\", \"Value >= 1000\", \"Due before today+7\", \"Owner is empty\". The columns are: %s", domain.Truncate(line, 80), columnNames(cols))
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
			} else if _, err := parseCell(c.col, p, time.UTC); err != nil {
				return invalid("the filter on %q needs a date like 2026-12-22, today or today+7", c.col.Name)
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
		col, err := findColumn(cols, name)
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
