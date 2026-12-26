package pages

import (
	"context"
	"crypto/rand"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
)

// ColumnInput describes a new column.
type ColumnInput struct {
	Name    string               `json:"name"`
	Type    string               `json:"type"`
	Unit    string               `json:"unit,omitempty"`
	Options []domain.OptionInput `json:"options,omitempty"`
	// After is the column it goes behind ("" = the end).
	After string `json:"after,omitempty"`
}

// shortID makes a random id of 9 characters. A bot copies ids by hand, so
// they are short and do not look alike (ULIDs made at once differ only at the end).
func shortID(prefix string) string {
	const letters = "0123456789abcdefghjkmnpqrstvwxyz"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = letters[b[i]&31]
	}
	return prefix + string(b)
}

func checkColumnName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", invalid("a column needs a name")
	}
	if utf8.RuneCountInString(name) > MaxColumnName {
		return "", invalid("the column name %q is longer than %d characters", domain.Truncate(name, 30), MaxColumnName)
	}
	switch foldName(name) {
	case "id", "version":
		return "", invalid("a column cannot be called %q: every row has its own", name)
	}
	return name, nil
}

// nameFree refuses a name that another live column has.
func nameFree(cols []domain.Column, name, exceptID string) error {
	for _, c := range cols {
		if !c.Deleted && c.ID != exceptID && foldName(c.Name) == foldName(name) {
			return invalid("there is already a column %q", c.Name)
		}
	}
	return nil
}

func newColumn(in ColumnInput, cols []domain.Column) (domain.Column, error) {
	c := domain.Column{ID: shortID("c")}
	var err error
	if c.Name, err = checkColumnName(in.Name); err != nil {
		return c, err
	}
	if err := nameFree(cols, c.Name, ""); err != nil {
		return c, err
	}
	if len(liveColumns(cols)) >= MaxColumns {
		return c, invalid("a table holds at most %d columns", MaxColumns)
	}
	if c.Type, err = checkColumnType(in.Type); err != nil {
		return c, err
	}
	c.Unit = domain.Truncate(strings.TrimSpace(in.Unit), 12)
	if c.Type != domain.ColChoice && len(in.Options) > 0 {
		return c, invalid("only a choice column has options (%q is %s)", c.Name, c.Type)
	}
	return c, addOptions(&c, in.Options)
}

func checkColumnType(t string) (string, error) {
	t = strings.ToLower(strings.TrimSpace(t))
	if t == "" {
		return domain.ColText, nil
	}
	if slices.Contains(domain.ColumnTypes, t) {
		return t, nil
	}
	return "", invalid("there is no column type %q; the types are %s", t, strings.Join(domain.ColumnTypes, ", "))
}

func addOptions(c *domain.Column, in []domain.OptionInput) error {
	for _, o := range in {
		name := strings.Join(strings.Fields(o.Name), " ")
		if name == "" {
			return invalid("a choice of %q has no name", c.Name)
		}
		if utf8.RuneCountInString(name) > optionNameRunes {
			return invalid("the choice %q is too long", domain.Truncate(name, 30))
		}
		same := func(o domain.ColumnOption) bool { return foldName(o.Name) == foldName(name) }
		i := slices.IndexFunc(c.Options, func(o domain.ColumnOption) bool { return !o.Deleted && same(o) })
		if i < 0 {
			if len(liveOptions(*c)) >= MaxOptions {
				return invalid("the column %q can have at most %d choices", c.Name, MaxOptions)
			}
			if i = slices.IndexFunc(c.Options, same); i < 0 {
				c.Options = append(c.Options, domain.ColumnOption{ID: shortID("o"), Name: name, Color: optionColor(o.Color, len(c.Options))})
				continue
			}
			c.Options[i].Deleted = false
		}
		if o.Color != "" {
			c.Options[i].Color = optionColor(o.Color, i)
		}
	}
	return nil
}

func optionColor(want string, i int) string {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "grey" {
		want = "gray"
	}
	for _, c := range optionColors {
		if c == want {
			return c
		}
	}
	return optionColors[i%len(optionColors)]
}

func cloneColumns(cols []domain.Column) []domain.Column {
	out := make([]domain.Column, len(cols))
	for i, c := range cols {
		c.Options = append([]domain.ColumnOption(nil), c.Options...)
		c.Was = append([]string(nil), c.Was...)
		out[i] = c
	}
	return out
}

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
		ce := columnEdit{edit: e, cols: cloneColumns(e.t.C.Columns), title: e.t.C.Title}
		if err := ce.run(in); err != nil {
			return err
		}
		if sameColumns(ce.cols, e.t.C.Columns) && ce.title == e.t.C.Title && len(e.ch.Ops) == 0 {
			return nil
		}
		op := domain.ChangeOp{Op: domain.OpColumns, ColumnsBefore: e.t.C.Columns, ColumnsAfter: ce.cols, TitleBefore: e.t.C.Title, TitleAfter: ce.title}
		e.t.C.Columns, e.t.C.Title = ce.cols, ce.title
		// First, so that an undo puts the columns back last.
		e.ch.Ops = append([]domain.ChangeOp{op}, e.ch.Ops...)
		e.ch.Kind = domain.ChangeColumns
		e.ch.Summary = ce.summary()
		return nil
	})
}

// columnEdit is a change of columns in the making. Its cells are changed in
// the edit at once; the columns and the title are stored at the end.
type columnEdit struct {
	*edit
	cols  []domain.Column
	title string
	done  []string // what was done, for the summary
}

func (ce *columnEdit) say(format string, a ...any) {
	ce.done = append(ce.done, fmt.Sprintf(format, a...))
}

func (ce *columnEdit) summary() string {
	if len(ce.done) == 0 {
		return "Changed a column"
	}
	s := strings.Join(ce.done, ", ")
	return domain.Truncate(strings.ToUpper(s[:1])+s[1:], 200)
}

func (ce *columnEdit) index(ref string) (int, error) {
	c, err := FindColumn(ce.cols, ref)
	return slices.IndexFunc(ce.cols, func(x domain.Column) bool { return x.ID == c.ID }), err
}

// run does the steps in this order: a column that comes back can be renamed
// in the same call, and the order can name the new columns.
func (ce *columnEdit) run(in ColumnsInput) error {
	for _, name := range in.Restore {
		if err := ce.restore(name); err != nil {
			return err
		}
	}
	for _, cc := range in.Change {
		if err := ce.changeColumn(cc); err != nil {
			return err
		}
	}
	for _, name := range in.Delete {
		i, err := ce.index(name)
		if err != nil {
			return err
		}
		ce.cols[i].Deleted = true
		ce.say("deleted the column %s", ce.cols[i].Name)
	}
	for _, ci := range in.Add {
		if err := ce.add(ci); err != nil {
			return err
		}
	}
	if err := ce.order(in.Order); err != nil {
		return err
	}
	if len(liveColumns(ce.cols)) == 0 {
		return invalid("a table needs at least one column")
	}
	return ce.retitle(in.Title)
}

func (ce *columnEdit) restore(name string) error {
	i := slices.IndexFunc(ce.cols, func(c domain.Column) bool { return c.Deleted && (foldName(c.Name) == foldName(name) || c.ID == name) })
	if i < 0 {
		return invalid("there is no deleted column %q", name)
	}
	c := &ce.cols[i]
	if nameFree(ce.cols, c.Name, c.ID) != nil {
		return invalid("there is a column %q now; rename it first", c.Name)
	}
	c.Deleted = false
	ce.say("brought back the column %s", c.Name)
	return nil
}

func (ce *columnEdit) changeColumn(cc ColumnChange) error {
	i, err := ce.index(cc.Column)
	if err != nil {
		return err
	}
	c := &ce.cols[i]
	if cc.Name != "" && cc.Name != c.Name {
		name, err := checkColumnName(cc.Name)
		if err != nil {
			return err
		}
		if err := nameFree(ce.cols, name, c.ID); err != nil {
			return err
		}
		ce.say("renamed the column %s to %s", c.Name, name)
		if !slices.Contains(c.Was, c.Name) {
			c.Was = append(c.Was, c.Name)
		}
		c.Name = name
	}
	if cc.Unit != nil {
		c.Unit = domain.Truncate(strings.TrimSpace(*cc.Unit), 12)
	}
	if cc.Type != "" && cc.Type != c.Type {
		if err := ce.convert(c, cc); err != nil {
			return err
		}
		ce.say("made %s a %s column", c.Name, c.Type)
	}
	if len(cc.AddOptions)+len(cc.RenameOptions)+len(cc.DeleteOptions) > 0 {
		if c.Type != domain.ColChoice {
			return invalid("only a choice column has choices (%q is %s)", c.Name, c.Type)
		}
		if err := changeOptions(c, cc); err != nil {
			return err
		}
		ce.say("changed the choices of %s", c.Name)
	}
	return nil
}

func (ce *columnEdit) add(ci ColumnInput) error {
	c, err := newColumn(ci, ce.cols)
	if err != nil {
		return err
	}
	at := len(ce.cols)
	if ci.After != "" {
		if at, err = ce.index(ci.After); err != nil {
			return err
		}
		at++
	}
	ce.cols = slices.Insert(ce.cols, at, c)
	ce.say("added the column %s", c.Name)
	return nil
}

func (ce *columnEdit) order(names []string) error {
	if len(names) == 0 {
		return nil
	}
	var front []domain.Column
	for _, name := range names {
		i, err := ce.index(name)
		if err != nil {
			return err
		}
		front = append(front, ce.cols[i])
		ce.cols = slices.Delete(ce.cols, i, i+1)
	}
	ce.cols = append(front, ce.cols...)
	ce.say("changed the order of the columns")
	return nil
}

func (ce *columnEdit) retitle(title string) error {
	if title = strings.TrimSpace(title); title == "" || title == ce.title {
		return nil
	}
	title, err := checkTitle(title)
	if err != nil {
		return err
	}
	ce.title = title
	ce.say("renamed the table to %s", title)
	return nil
}

// sameColumns compares columns; an empty list and none are the same.
func sameColumns(a, b []domain.Column) bool {
	return reflect.DeepEqual(cloneColumns(a), cloneColumns(b))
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
					return invalid("%q cannot become a choice column (%v). Its data was not changed", old.Name, err)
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
		op := domain.ChangeOp{Op: domain.OpCells, Row: r.ID, Before: map[string]any{c.ID: v}, After: map[string]any{c.ID: nv}}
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
