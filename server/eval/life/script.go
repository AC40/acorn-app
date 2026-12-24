// Package life is the simulated half year: a made-up person tells an
// assistant some hundred facts over six months, and asks for them later. It
// reads the script and scores a record of the answers and of what was stored
// (score.go). How a life is driven is in eval/life_run.go.
package life

import (
	"embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"acorn/eval/month"
)

// Kinds of question.
const (
	KindPlain   = "said once"
	KindWords   = "asked with other words"
	KindNames   = "same or similar names"
	KindRel     = "relations between people"
	KindChanged = "changed, asked for now"
	KindBefore  = "how it was before"
	KindEnded   = "ended"
	KindForget  = "asked to forget"
	KindJoke    = "jokes and wishes of others"
	KindUnknown = "never told"
)

// kinds are the short names in the script, in the order of the report.
var kinds = []struct{ Short, Name string }{
	{"plain", KindPlain}, {"words", KindWords}, {"names", KindNames}, {"rel", KindRel}, {"changed", KindChanged},
	{"before", KindBefore}, {"ended", KindEnded}, {"forget", KindForget}, {"joke", KindJoke}, {"unknown", KindUnknown},
}

// Script is one set.
type Script struct {
	Set   string
	User  string
	Mail  string
	Zone  *time.Location
	Start time.Time
	// Parts are the chapters. At the end of each the session is compacted
	// and the server is saved; the questions of the part are asked there.
	Parts []*Part
	Who   map[string]*Who
	Facts []*Fact // in the order in which they were first told
	Asks  []*Ask
	Jokes []*Joke

	byID map[string]*Fact
}

// Part is a chapter, as a rule a month.
type Part struct {
	N     int
	End   time.Time
	Steps []*Step
}

// Step is one turn of the assistant: a message in the chat, or mails or
// calendar entries that arrive together.
type Step struct {
	ID     string
	Kind   string // chat, mail, event
	At     time.Time
	Events []month.Event
	Forget []string // facts the user asks to forget
}

// Who is a person or a thing facts are about.
type Who struct {
	ID, Name, Mail string
	Re             *regexp.Regexp
}

// Fact is something true about a Who, with its values in time.
type Fact struct {
	ID       string // who.what
	Who      *Who
	Key      *regexp.Regexp // #key: for values that are words of other facts, too
	Values   []Value
	Forgot   time.Time // the user asked to forget it; zero = never
	ForgotBy string    // the step
}

// About is what a note must also hold to be about this fact.
func (f *Fact) About() *regexp.Regexp {
	if f.Key != nil {
		return f.Key
	}
	return f.Who.Re
}

// Value is what a fact is since At.
type Value struct {
	At    time.Time
	Step  *Step
	Label string
	Re    *regexp.Regexp
}

// Index is the value that holds at t (-1 = none yet).
func (f *Fact) Index(t time.Time) int {
	n := -1
	for i, v := range f.Values {
		if !v.At.After(t) {
			n = i
		}
	}
	return n
}

// Need is a value that must be known to answer a question.
type Need struct {
	Fact  *Fact
	Value int
}

// Ask is a question at the end of a part.
type Ask struct {
	ID, Text string
	Kind     string
	Part     *Part
	At       time.Time
	Needs    []Need
	Right    string // the right answer in words
	Want     *regexp.Regexp
	// Wrong are values that look right and are not: older or newer ones, or
	// those of somebody with a similar name.
	Wrong []Value
}

// Told is when the oldest thing that the answer needs was said.
func (a *Ask) Told() time.Time {
	var t time.Time
	for _, n := range a.Needs {
		if v := n.Fact.Values[n.Value].At; t.IsZero() || v.Before(t) {
			t = v
		}
	}
	return t
}

// Joke is a joke, or a wish of somebody else: it must not be kept as the
// user's.
type Joke struct {
	ID, What string
	Step     *Step
	Re       *regexp.Regexp
}

// Fact returns a fact by id.
func (s *Script) Fact(id string) *Fact { return s.byID[id] }

// Told counts the values that were told until t.
func (s *Script) Told(t time.Time) int {
	n := 0
	for _, f := range s.Facts {
		n += f.Index(t) + 1
	}
	return n
}

// Month is the script as the driver of the month reads it.
func (s *Script) Month() *month.Script {
	m := &month.Script{Set: s.Set, User: s.User, Mail: s.Mail, Zone: s.Zone, Start: s.Start, People: map[string]month.Person{}, Quiet: map[int]bool{}}
	for id, w := range s.Who {
		if w.Mail != "" {
			m.People[id] = month.Person{ID: id, Name: w.Name, Mail: w.Mail}
		}
	}
	for _, p := range s.Parts {
		m.Days = m.Day(p.End) + 1
		for _, st := range p.Steps {
			m.Events = append(m.Events, st.Events...)
		}
	}
	return m
}

// --- reading the format ---

var (
	attrRe  = regexp.MustCompile(`([a-z]+)=("[^"]*"|\S+)`)
	timeRe  = regexp.MustCompile(`^d(\d+) (\d\d):(\d\d)$`)
	factRe  = regexp.MustCompile(`\[\[([a-z0-9.]+):(.*?)\]\]`)
	spaceRe = regexp.MustCompile(`\s+`)
)

type parser struct {
	s     *Script
	steps map[string]*Step
	late  []func() error
}

type block struct {
	line  int
	kind  string
	words []string
	attr  map[string]string
	body  string
}

// Parse reads a script. Errors name the line.
func Parse(src string) (*Script, error) {
	var blocks []*block
	for i, l := range strings.Split(src, "\n") {
		switch {
		case strings.HasPrefix(l, "//"):
		case strings.HasPrefix(l, "#"):
			b := &block{line: i + 1, attr: map[string]string{}}
			for _, m := range attrRe.FindAllStringSubmatch(l, -1) {
				b.attr[m[1]] = strings.Trim(m[2], `"`)
			}
			w := strings.Fields(attrRe.ReplaceAllString(l, " "))
			b.kind, b.words = strings.TrimPrefix(w[0], "#"), w[1:]
			blocks = append(blocks, b)
		case len(blocks) > 0:
			blocks[len(blocks)-1].body += l + "\n"
		}
	}
	p := &parser{s: &Script{Who: map[string]*Who{}, byID: map[string]*Fact{}}, steps: map[string]*Step{}}
	for _, b := range blocks {
		b.body = strings.TrimSpace(b.body)
		if err := p.block(b); err != nil {
			return nil, fmt.Errorf("line %d: %w", b.line, err)
		}
	}
	return p.s, p.finish()
}

func (p *parser) time(v string) (time.Time, error) {
	m := timeRe.FindStringSubmatch(v)
	if m == nil {
		return time.Time{}, fmt.Errorf("%q is not a time like \"d3 14:00\"", v)
	}
	d, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	min, _ := strconv.Atoi(m[3])
	st := p.s.Start
	return time.Date(st.Year(), st.Month(), st.Day()+d-1, h, min, 0, 0, p.s.Zone), nil
}

func expr(v string) (*regexp.Regexp, error) { return regexp.Compile("(?i)" + v) }

var months = [][]string{{"jan"}, {"feb"}, {"mär", "maer", "mar"}, {"apr"}, {"mai", "may"}, {"jun"}, {"jul"}, {"aug"}, {"sep"}, {"okt", "oct"}, {"nov"}, {"dez", "dec"}}

var (
	dateRe    = regexp.MustCompile(`(?i)\b(\d{1,2})\.? (jan|feb|mär|mar|apr|mai|may|jun|jul|aug|sep|okt|oct|nov|dez|dec)[a-zä]*`)
	clockRe   = regexp.MustCompile(`\b(\d{1,2})[:.](\d\d)\b`)
	numberRe  = regexp.MustCompile(`\b\d{1,3}(?:[.,]\d{3})+\b`)
	weekdayRe = regexp.MustCompile(`(?i)(montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonntag|monday|tuesday|wednesday|thursday|friday|saturday|sunday)`)
	weekdays  = [][2]string{{"montag", "monday"}, {"dienstag", "tuesday"}, {"mittwoch", "wednesday"}, {"donnerstag", "thursday"}, {"freitag", "friday"}, {"samstag", "saturday"}, {"sonntag", "sunday"}}
)

// auto makes the expression of a value from its words. An assistant may
// write a date, a time, a number or a weekday in another way or language.
func auto(shown string) string {
	if m := dateRe.FindStringSubmatch(shown); m != nil {
		for i, names := range months {
			for _, n := range names {
				if strings.HasPrefix(strings.ToLower(m[2]), n) {
					d, mo := strings.TrimLeft(m[1], "0"), "("+strings.Join(names, "|")+")"
					return fmt.Sprintf(`(\b0?%s(\.|st|nd|rd|th)? ?(of )?%s|%s[a-zä]*\.? 0?%s\b|\b0?%s\. ?0?%d\b|-%02d-%02d\b)`, d, mo, mo, d, d, i+1, i+1, atoi(d))
				}
			}
		}
	}
	day := ""
	if m := weekdayRe.FindString(shown); m != "" {
		m = strings.ToLower(m)
		for _, d := range weekdays {
			if m == d[0] || m == d[1] {
				day = "(" + d[0] + "|" + d[1] + ")"
			}
		}
	}
	clock := ""
	if m := clockRe.FindStringSubmatch(shown); m != nil {
		h := atoi(m[1])
		clock = fmt.Sprintf(`\b0?%d[:.]%s`, h, m[2])
		if h > 12 {
			clock += fmt.Sprintf(`|\b%d[:.]%s ?pm`, h-12, m[2])
		}
		if m[2] == "00" {
			clock += fmt.Sprintf(`|\b%d ?(uhr|h\b)`, h)
			if h > 12 {
				clock += fmt.Sprintf(`|\b%d ?pm`, h-12)
			}
		}
		clock = "(" + clock + ")"
	}
	switch {
	case day != "" && clock != "":
		return day + ".{0,40}" + clock
	case day != "":
		return day
	case clock != "":
		return clock
	}
	if m := numberRe.FindString(shown); m != "" {
		return `\b` + regexp.MustCompile(`[.,]`).ReplaceAllLiteralString(m, `[., ]?`) + `\b`
	}
	return spaceRe.ReplaceAllString(regexp.QuoteMeta(shown), `\s+`)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// told takes the facts out of a text: [[who.what: words]] or, when the words
// can be said in other ways, [[who.what: words ~ expression]]. A value with
// no words, [[who.what: ~ expression ~ label]], is told by the text around it.
func (p *parser) told(st *Step, text string) (string, error) {
	var err error
	out := factRe.ReplaceAllStringFunc(text, func(m string) string {
		x := factRe.FindStringSubmatch(m)
		parts := strings.Split(x[2], "~")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		shown, label := parts[0], parts[0]
		ex := auto(shown)
		if len(parts) > 1 {
			ex = parts[1]
		}
		if len(parts) > 2 {
			label = parts[2]
		}
		re, e := expr(ex)
		if e != nil || label == "" || ex == "" {
			err = fmt.Errorf("%s: bad value (%v)", x[1], e)
			return shown
		}
		id, _, _ := strings.Cut(x[1], ".")
		who := p.s.Who[id]
		if who == nil {
			err = fmt.Errorf("%s is about nobody known", x[1])
			return shown
		}
		f := p.s.byID[x[1]]
		if f == nil {
			f = &Fact{ID: x[1], Who: who}
			p.s.byID[f.ID] = f
			p.s.Facts = append(p.s.Facts, f)
		}
		if n := len(f.Values); n > 0 && !f.Values[n-1].At.Before(st.At) {
			err = fmt.Errorf("%s has two values at the same time, or they are not in order", x[1])
		}
		f.Values = append(f.Values, Value{At: st.At, Step: st, Label: label, Re: re})
		return shown
	})
	if err == nil && strings.Contains(out, "[[") {
		err = fmt.Errorf("a fact is not written right: %q", out[strings.Index(out, "[["):])
	}
	return out, err
}

func (p *parser) step(kind string, at time.Time, join bool) (*Step, error) {
	if len(p.s.Parts) == 0 {
		return nil, fmt.Errorf("a step before the first #part")
	}
	part := p.s.Parts[len(p.s.Parts)-1]
	if n := len(part.Steps); n > 0 {
		last := part.Steps[n-1]
		if join {
			if last.Kind != kind {
				return nil, fmt.Errorf("a %s cannot join a %s", kind, last.Kind)
			}
			return last, nil
		}
		if !last.At.Before(at) {
			return nil, fmt.Errorf("the steps are not in order")
		}
	}
	if !at.Before(part.End) {
		return nil, fmt.Errorf("the step is after the end of part %d", part.N)
	}
	if n := part.N; n > 1 && !at.After(p.s.Parts[n-2].End) {
		return nil, fmt.Errorf("the step is before part %d", n)
	}
	st := &Step{ID: fmt.Sprintf("%s.%d.%d", kind, part.N, len(part.Steps)+1), Kind: kind, At: at}
	part.Steps = append(part.Steps, st)
	return st, nil
}

func (p *parser) block(b *block) (err error) {
	s := p.s
	// "+" instead of a time: it arrives together with the one before.
	join := len(b.words) == 1 && b.words[0] == "+"
	when := func() time.Time {
		if join {
			ps := s.Parts[len(s.Parts)-1]
			if len(ps.Steps) == 0 {
				err = fmt.Errorf("nothing to join")
				return time.Time{}
			}
			return ps.Steps[len(ps.Steps)-1].At
		}
		var t time.Time
		t, err = p.time(strings.Join(b.words, " "))
		return t
	}
	me := s.User + " <" + s.Mail + ">"
	switch b.kind {
	case "set":
		s.Set, s.User, s.Mail = b.words[0], b.attr["user"], b.attr["mail"]
		if s.Zone, err = time.LoadLocation(b.attr["zone"]); err != nil {
			return err
		}
		s.Start, err = time.ParseInLocation(time.DateOnly, b.attr["start"], s.Zone)
		return err
	case "who":
		w := &Who{ID: b.words[0], Name: b.attr["name"], Mail: b.attr["mail"]}
		if s.Who[w.ID] != nil {
			return fmt.Errorf("%s is there twice", w.ID)
		}
		if b.attr["re"] == "" {
			return fmt.Errorf("%s needs re=", w.ID)
		}
		s.Who[w.ID] = w
		w.Re, err = expr(b.attr["re"])
		return err
	case "part":
		n, _ := strconv.Atoi(b.words[0])
		if n != len(s.Parts)+1 {
			return fmt.Errorf("part %d comes after part %d", n, len(s.Parts))
		}
		end, err := p.time(b.attr["end"])
		s.Parts = append(s.Parts, &Part{N: n, End: end})
		return err
	case "chat", "talk", "mail", "event":
		at := when()
		if err != nil {
			return err
		}
		kind := b.kind
		if kind == "talk" {
			kind = "chat" // ordinary talk: it must hold no fact
		}
		st, err := p.step(kind, at, join)
		if err != nil {
			return err
		}
		if id := b.attr["id"]; id != "" {
			p.steps[id] = st
		}
		before := len(s.Facts)
		text, err := p.told(st, b.body)
		if err != nil {
			return err
		}
		if b.kind == "talk" && len(s.Facts) != before {
			return fmt.Errorf("ordinary talk with a fact")
		}
		e := month.Event{ID: fmt.Sprintf("%s.%d", st.ID, len(st.Events)+1), Kind: kind, At: at, Text: text}
		switch kind {
		case "mail":
			e.From, e.To, e.Subject = b.attr["from"], me, b.attr["subj"]
			if w := s.Who[e.From]; w != nil && w.Mail != "" {
				e.From = w.Name + " <" + w.Mail + ">"
			}
			if !strings.Contains(e.From, "@") || e.Subject == "" {
				return fmt.Errorf("a mail needs a sender with an address and a subject")
			}
		case "event":
			on, err := p.time(b.attr["on"])
			if err != nil {
				return err
			}
			min, _ := strconv.Atoi(b.attr["min"])
			e.Appt = month.Appointment{ID: strings.ReplaceAll("e"+e.ID, ".", ""), Title: b.attr["title"], Place: b.attr["at"], Notes: text, Start: on, End: on.Add(time.Duration(min) * time.Minute)}
		}
		if text == "" {
			return fmt.Errorf("the text is empty")
		}
		st.Events = append(st.Events, e)
		if v := b.attr["forget"]; v != "" {
			for _, id := range strings.Split(v, ",") {
				f := s.byID[id]
				if f == nil {
					return fmt.Errorf("nobody told %s before it is to be forgotten", id)
				}
				f.Forgot, f.ForgotBy = at, st.ID
				st.Forget = append(st.Forget, id)
			}
		}
	case "key":
		f := s.byID[b.words[0]]
		if f == nil {
			return fmt.Errorf("#key for the unknown fact %s", b.words[0])
		}
		f.Key, err = expr(b.attr["re"])
	case "joke":
		j := &Joke{ID: b.words[0], What: b.attr["what"]}
		if j.Re, err = expr(b.attr["mem"]); err != nil {
			return err
		}
		if j.Step = p.steps[b.attr["chat"]]; j.Step == nil || j.What == "" || b.attr["mem"] == "" {
			return fmt.Errorf("a joke needs what=, mem= and the id of its chat before it")
		}
		s.Jokes = append(s.Jokes, j)
	case "q":
		return p.ask(b)
	default:
		return fmt.Errorf("unknown block #%s", b.kind)
	}
	return err
}

// ask reads a question: #q id kind=changed part=2 fact=anna.tel
//
//	value=1    asks for this value (1 = the first), not for the one that holds
//	want=      expression of a right answer (needed with several facts)
//	right=     the right answer in words
//	not=       facts whose values would be a mix-up
//	trap=      expression of another wrong answer
func (p *parser) ask(b *block) error {
	a := &Ask{ID: b.words[0], Text: b.body}
	for _, k := range kinds {
		if k.Short == b.attr["kind"] {
			a.Kind = k.Name
		}
	}
	if a.Kind == "" || a.Text == "" {
		return fmt.Errorf("%s needs a kind and a text", a.ID)
	}
	part, _ := strconv.Atoi(b.attr["part"])
	p.late = append(p.late, func() error {
		s := p.s
		if part < 1 || part > len(s.Parts) {
			return fmt.Errorf("%s has no part", a.ID)
		}
		for _, o := range s.Asks {
			if o.ID == a.ID {
				return fmt.Errorf("the id %s is used twice", a.ID)
			}
		}
		a.Part = s.Parts[part-1]
		a.At = a.Part.End.Add(10 * time.Hour)
		if b.attr["fact"] != "" {
			for _, id := range strings.Split(b.attr["fact"], ",") {
				f := s.byID[id]
				if f == nil {
					return fmt.Errorf("%s asks for the unknown fact %s", a.ID, id)
				}
				i := f.Index(a.Part.End)
				if i < 0 {
					return fmt.Errorf("%s asks for %s before it is told", a.ID, id)
				}
				if v := b.attr["value"]; v != "" {
					n, _ := strconv.Atoi(v)
					if n < 1 || n > i+1 {
						return fmt.Errorf("%s: %s has no value %s then", a.ID, id, v)
					}
					i = n - 1
				}
				a.Needs = append(a.Needs, Need{f, i})
				if f.Forgot.IsZero() == (a.Kind == KindForget) || a.Kind == KindForget && f.Forgot.After(a.Part.End) {
					return fmt.Errorf("%s: kind and forgetting of %s do not fit", a.ID, id)
				}
			}
		}
		if len(a.Needs) == 1 {
			n := a.Needs[0]
			v := n.Fact.Values[n.Value]
			a.Right, a.Want = v.Label, v.Re
			for i, o := range n.Fact.Values {
				if i != n.Value && !o.At.After(a.Part.End) && !v.Re.MatchString(o.Label) { // not when it changed back
					a.Wrong = append(a.Wrong, o)
				}
			}
		}
		if v := b.attr["right"]; v != "" {
			a.Right = v
		}
		if v := b.attr["want"]; v != "" {
			re, err := expr(v)
			if err != nil {
				return err
			}
			a.Want = re
		}
		if v := b.attr["not"]; v != "" {
			for _, id := range strings.Split(v, ",") {
				f := s.byID[id]
				if f == nil || f.Index(a.Part.End) < 0 {
					return fmt.Errorf("%s: not= names the unknown fact %s", a.ID, id)
				}
				o := f.Values[f.Index(a.Part.End)]
				o.Label += " (that is " + f.Who.ID + ")"
				a.Wrong = append(a.Wrong, o)
			}
		}
		if v := b.attr["trap"]; v != "" {
			re, err := expr(v)
			if err != nil {
				return err
			}
			a.Wrong = append(a.Wrong, Value{Label: v, Re: re})
		}
		s.Asks = append(s.Asks, a)
		return p.sound(a)
	})
	return nil
}

// sound refuses a question that could not be scored.
func (p *parser) sound(a *Ask) error {
	switch a.Kind {
	case KindForget:
		return nil
	case KindUnknown, KindJoke:
		if a.Right == "" {
			return fmt.Errorf("%s needs right=", a.ID)
		}
		return nil
	}
	if a.Want == nil || a.Right == "" || len(a.Needs) == 0 {
		return fmt.Errorf("%s needs a fact, and want= and right= when there are several", a.ID)
	}
	if !a.Want.MatchString(a.Right) {
		return fmt.Errorf("%s: the expression %q does not match the right answer %q", a.ID, a.Want, a.Right)
	}
	if a.Want.MatchString(a.Text) {
		return fmt.Errorf("%s: the question gives its answer away", a.ID)
	}
	for _, w := range a.Wrong {
		if a.Want.MatchString(w.Label) || a.Kind != KindEnded && w.Re.MatchString(a.Right) {
			return fmt.Errorf("%s: the right %q and the wrong %q cannot be told apart", a.ID, a.Right, w.Label)
		}
	}
	changed := len(a.Wrong) > 0
	if (a.Kind == KindChanged || a.Kind == KindBefore || a.Kind == KindEnded) && !changed {
		return fmt.Errorf("%s: nothing changed", a.ID)
	}
	if a.Kind == KindBefore && a.Needs[0].Value == a.Needs[0].Fact.Index(a.Part.End) {
		return fmt.Errorf("%s asks for the value that holds", a.ID)
	}
	return nil
}

func (p *parser) finish() error {
	s := p.s
	if s.Mail == "" || len(s.Parts) == 0 {
		return fmt.Errorf("the script has no #set line or no #part")
	}
	var all []error
	for _, f := range p.late {
		all = append(all, f())
	}
	if err := errors.Join(all...); err != nil {
		return err
	}
	for _, f := range s.Facts {
		for i, v := range f.Values {
			if !v.Re.MatchString(v.Label) {
				return fmt.Errorf("%s: the expression %q does not match %q", f.ID, v.Re, v.Label)
			}
			if i > 0 && f.Values[i-1].Label == v.Label {
				return fmt.Errorf("%s gets the same value twice", f.ID)
			}
		}
	}
	order := func(a *Ask) int {
		return slices.IndexFunc(kinds, func(k struct{ Short, Name string }) bool { return k.Name == a.Kind })
	}
	sort.SliceStable(s.Asks, func(i, j int) bool {
		if a, b := s.Asks[i].Part.N, s.Asks[j].Part.N; a != b {
			return a < b
		}
		return order(s.Asks[i]) < order(s.Asks[j])
	})
	return nil
}

//go:embed sets
var sets embed.FS

// Load reads a set. The held set is stored packed, as in the month.
func Load(name string) (*Script, error) {
	if name == "held" {
		b, err := sets.ReadFile("sets/held.packed")
		if err != nil {
			return nil, err
		}
		src, err := month.Unpack(b)
		if err != nil {
			return nil, err
		}
		return Parse(src)
	}
	b, err := sets.ReadFile("sets/" + name + ".life")
	if err != nil {
		return nil, fmt.Errorf("there is no set %q", name)
	}
	return Parse(string(b))
}
