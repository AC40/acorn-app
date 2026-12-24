package pages

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
)

// Limits of collections.
const (
	MaxCollections  = 12
	MaxColumns      = 40
	MaxOptions      = 60
	MaxRows         = 5000
	MaxRowsPerCall  = 500
	MaxCell         = 10000   // characters in one cell
	MaxData         = 8 << 20 // bytes of cells in one collection
	MaxColumnName   = 60
	optionNameRunes = 80
)

// optionColors are the colours of choices; the apps draw them in their theme.
var optionColors = []string{"blue", "green", "yellow", "purple", "red", "gray"}

const (
	dayLayout  = "2006-01-02"
	timeLayout = "2006-01-02T15:04"
)

func liveColumns(cols []domain.Column) []domain.Column {
	out := make([]domain.Column, 0, len(cols))
	for _, c := range cols {
		if !c.Deleted {
			out = append(out, c)
		}
	}
	return out
}

func columnNames(cols []domain.Column) string {
	var n []string
	for _, c := range liveColumns(cols) {
		n = append(n, c.Name)
	}
	return strings.Join(n, ", ")
}

func foldName(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// findColumn returns the column with this name, id or earlier name.
func findColumn(cols []domain.Column, ref string) (domain.Column, error) {
	want := foldName(ref)
	for _, pass := range []func(domain.Column) bool{
		func(c domain.Column) bool { return !c.Deleted && (foldName(c.Name) == want || c.ID == ref) },
		func(c domain.Column) bool {
			for _, w := range c.Was {
				if !c.Deleted && foldName(w) == want {
					return true
				}
			}
			return false
		},
	} {
		for _, c := range cols {
			if pass(c) {
				return c, nil
			}
		}
	}
	for _, c := range cols {
		if c.Deleted && (foldName(c.Name) == want || c.ID == ref) {
			return c, invalid("the column %q was deleted (its data is kept; data_columns can restore it). The columns are: %s", c.Name, columnNames(cols))
		}
	}
	return domain.Column{}, invalid("there is no column %q. The columns are: %s", ref, columnNames(cols))
}

func liveOptions(c domain.Column) []domain.ColumnOption {
	var out []domain.ColumnOption
	for _, o := range c.Options {
		if !o.Deleted {
			out = append(out, o)
		}
	}
	return out
}

func optionNames(c domain.Column) string {
	var n []string
	for _, o := range liveOptions(c) {
		n = append(n, o.Name)
	}
	return strings.Join(n, ", ")
}

// parseCell checks a value for a column and returns it as it is stored
// (nil = empty). loc is the user's time zone.
func parseCell(c domain.Column, v any, loc *time.Location) (any, error) {
	bad := func(want string) error {
		return invalid("%q is not valid for the column %q: %s", domain.Truncate(plainValue(v), 60), c.Name, want)
	}
	if s, ok := v.(string); ok {
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return nil, invalid("the value for %q is not valid text", c.Name)
		}
		if strings.TrimSpace(s) == "" {
			return nil, nil
		}
		if utf8.RuneCountInString(s) > MaxCell {
			return nil, invalid("the value for %q is longer than %d characters", c.Name, MaxCell)
		}
	}
	switch v.(type) {
	case nil:
		return nil, nil
	case string, float64, bool:
	case int:
		v = float64(v.(int))
	default:
		return nil, bad("give text, a number, true or false, or null")
	}
	switch c.Type {
	case domain.ColNumber:
		f, ok := v.(float64)
		if s, isText := v.(string); isText {
			n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			f, ok = n, err == nil
		}
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, bad("it needs a number without a unit, like 1250.5")
		}
		return f, nil
	case domain.ColCheckbox:
		switch t := v.(type) {
		case bool:
			if t {
				return true, nil
			}
			return nil, nil
		case string:
			switch strings.ToLower(strings.TrimSpace(t)) {
			case "true", "yes", "x", "1", "done":
				return true, nil
			case "false", "no", "0":
				return nil, nil
			}
		}
		return nil, bad("it needs true or false")
	case domain.ColDate:
		s, ok := v.(string)
		if !ok {
			return nil, bad("it needs a date like 2026-12-22 or 2026-12-22T15:30")
		}
		s = strings.TrimSpace(s)
		if _, err := time.Parse(dayLayout, s); err == nil {
			return s, nil
		}
		for _, l := range []string{timeLayout, "2006-01-02 15:04", "2006-01-02T15:04:05"} {
			if t, err := time.Parse(l, s); err == nil {
				return t.Format(timeLayout), nil
			}
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.In(loc).Format(timeLayout), nil
		}
		return nil, bad("it needs a date like 2026-12-22 or 2026-12-22T15:30")
	case domain.ColChoice:
		s := strings.TrimSpace(plainValue(v))
		for _, o := range c.Options {
			if o.ID == s {
				return o.ID, nil
			}
		}
		for _, o := range liveOptions(c) {
			if foldName(o.Name) == foldName(s) {
				return o.ID, nil
			}
		}
		return nil, bad("the choices are " + optionNames(c) + " (data_columns can add one)")
	case domain.ColLink:
		s := strings.TrimSpace(plainValue(v))
		if u, ok := cleanLink(s); ok {
			return u, nil
		}
		return nil, bad("it needs a web address (https://…) or an email address")
	case domain.ColPerson:
		return strings.Join(strings.Fields(plainValue(v)), " "), nil
	}
	return plainValue(v), nil
}

var (
	reMail   = regexp.MustCompile(`^[^\s@:/]+@[^\s@:/]+\.[^\s@:/]+$`)
	reDomain = regexp.MustCompile(`^[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)+(:\d+)?([/?#]\S*)?$`)
)

// cleanLink accepts http, https and mailto addresses only.
func cleanLink(s string) (string, bool) {
	switch {
	case reMail.MatchString(s):
		return "mailto:" + s, true
	case reDomain.MatchString(s):
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || strings.ContainsAny(s, " \n\t<>\"") {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return s, u.Host != ""
	case "mailto":
		return s, u.Opaque != ""
	}
	return "", false
}

// plainValue is a raw JSON value as text.
func plainValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// cellText is a stored value as people and bots read it.
func cellText(c domain.Column, v any) string {
	if v == nil {
		return ""
	}
	switch c.Type {
	case domain.ColChoice:
		for _, o := range c.Options {
			if o.ID == v {
				return o.Name
			}
		}
	case domain.ColCheckbox:
		return "yes"
	}
	return plainValue(v)
}

// cellForBot is a stored value for a tool result: choices by name.
func cellForBot(c domain.Column, v any) any {
	if c.Type == domain.ColChoice {
		return cellText(c, v)
	}
	return v
}

// rowLabel names a row in a summary: its first text cell, else its first
// cell with a value.
func rowLabel(cols []domain.Column, r domain.CollectionRow) string {
	live := liveColumns(cols)
	for _, textOnly := range []bool{true, false} {
		for _, c := range live {
			if textOnly && c.Type != domain.ColText && c.Type != domain.ColPerson {
				continue
			}
			if t := strings.Join(strings.Fields(cellText(c, r.Cells[c.ID])), " "); t != "" {
				return domain.Truncate(t, 60)
			}
		}
	}
	return "a row"
}

// --- columns ---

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

func newColumn(in ColumnInput, cols []domain.Column) (domain.Column, error) {
	c := domain.Column{ID: shortID("c")}
	var err error
	if c.Name, err = checkColumnName(in.Name); err != nil {
		return c, err
	}
	for _, o := range liveColumns(cols) {
		if foldName(o.Name) == foldName(c.Name) {
			return c, invalid("there is already a column %q", o.Name)
		}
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
	for _, k := range domain.ColumnTypes {
		if t == k {
			return t, nil
		}
	}
	return "", invalid("there is no column type %q; the types are %s", t, strings.Join(domain.ColumnTypes, ", "))
}

func addOptions(c *domain.Column, in []domain.OptionInput) error {
next:
	for _, o := range in {
		name := strings.Join(strings.Fields(o.Name), " ")
		if name == "" {
			return invalid("a choice of %q has no name", c.Name)
		}
		if utf8.RuneCountInString(name) > optionNameRunes {
			return invalid("the choice %q is too long", domain.Truncate(name, 30))
		}
		for i := range c.Options {
			if foldName(c.Options[i].Name) == foldName(name) {
				c.Options[i].Deleted = false
				if o.Color != "" {
					c.Options[i].Color = optionColor(o.Color, i)
				}
				continue next
			}
		}
		if len(liveOptions(*c)) >= MaxOptions {
			return invalid("the column %q can have at most %d choices", c.Name, MaxOptions)
		}
		c.Options = append(c.Options, domain.ColumnOption{ID: shortID("o"), Name: name, Color: optionColor(o.Color, len(c.Options))})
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

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// FindColumn returns a collection's column by its name, id or earlier name.
func FindColumn(c domain.Collection, ref string) (domain.Column, error) {
	return findColumn(c.Columns, ref)
}

// CellForBot is a stored value as tools show it: choices by name.
func CellForBot(c domain.Column, v any) any { return cellForBot(c, v) }
