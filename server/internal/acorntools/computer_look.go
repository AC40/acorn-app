package acorntools

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
	"acorn/internal/vault"
)

const (
	outlineLimit     = 8000
	fullOutlineLimit = 60000
	usualNodes       = 800
	mostNodes        = 3000
	diffTime         = 10 * time.Minute
	controlTime      = 2 * time.Hour
)

type tree struct {
	App       string     `json:"app"`
	BundleID  string     `json:"bundleId"`
	PID       int        `json:"pid"`
	Windows   int        `json:"windows"`
	Truncated bool       `json:"truncated"`
	Text      string     `json:"text"`
	Nodes     []treeNode `json:"nodes"`
}

type treeNode struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Title       string `json:"title"`
	Label       string `json:"label"`
	Value       string `json:"value"`
	Placeholder string `json:"placeholder"`
	Identifier  string `json:"identifier"`
	Editable    bool   `json:"editable"`
}

func (n treeNode) words(hide *vault.Scrubber) string {
	name := cmp.Or(n.Title, n.Label, n.Placeholder, n.Identifier)
	if name == "" && !n.Editable {
		name = n.Value
	}
	return approvals.ControlWords(n.Role, hide.String(name))
}

func readTree(raw json.RawMessage) (tree, bool) {
	var t tree
	return t, json.Unmarshal(raw, &t) == nil && t.Text != ""
}

type outlineLine struct{ id, text string }

type outline struct {
	app      string
	names    []string
	windows  int
	cut      bool
	lines    []outlineLine
	controls map[string]string
}

var elementLine = regexp.MustCompile(`^\s*([wm][0-9]+(?:\.[0-9]+)*) `)

func (c *onComputer) outline(t tree) outline {
	o := outline{app: c.hide.String(t.App), names: []string{t.App, t.BundleID, strconv.Itoa(t.PID)}, windows: t.Windows, cut: t.Truncated, controls: map[string]string{}}
	for _, l := range strings.Split(c.hide.String(t.Text), "\n") {
		if m := elementLine.FindStringSubmatch(l); m != nil {
			o.lines = append(o.lines, outlineLine{m[1], l})
		}
	}
	for _, n := range t.Nodes {
		o.controls[n.ID] = n.words(c.hide)
	}
	return o
}

func (o outline) isApp(ref string) bool {
	short := strings.TrimSuffix(strings.ToLower(ref), ".app")
	return slices.ContainsFunc(o.names, func(n string) bool { return n != "" && (strings.EqualFold(n, ref) || strings.EqualFold(n, short)) })
}

func (o outline) sameAs(b outline) bool {
	return o.windows == b.windows && slices.Equal(o.lines, b.lines)
}

func (c *onComputer) read(ctx context.Context, app string, window *int, nodes int) (outline, error) {
	args := map[string]any{"app": app, "maxNodes": nodes}
	if nodes == mostNodes {
		args["maxDepth"] = 60
	}
	if window != nil {
		args["window"] = *window
	}
	raw, err := c.do(ctx, "ui_tree", args, 0)
	if err != nil {
		return outline{}, err
	}
	t, _ := readTree(raw)
	return c.outline(t), nil
}

type seenApps struct {
	mu   sync.Mutex
	apps map[string]seenApp
}

type seenApp struct {
	at    time.Time
	shown map[string]bool
	outline
}

func (c *onComputer) seenKey(app string) string {
	return c.at.Session.String() + "\n" + c.dev.ID + "\n" + strings.ToLower(app)
}

func inWindow(id string, window *int) bool {
	if window == nil {
		return true
	}
	w := fmt.Sprintf("w%d", *window)
	return id == w || strings.HasPrefix(id, w+".")
}

func (c *onComputer) remember(app string, window *int, now outline) (before []outlineLine, known bool) {
	s := &c.p.seen
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.apps == nil {
		s.apps = map[string]seenApp{}
	}
	for k, v := range s.apps {
		if time.Since(v.at) > controlTime {
			delete(s.apps, k)
		}
	}
	key := c.seenKey(app)
	old, had := s.apps[key]
	fresh := had && time.Since(old.at) < diffTime
	next := seenApp{time.Now(), old.shown, outline{app: now.app, windows: now.windows, controls: map[string]string{}}}
	if !fresh {
		next.shown = map[string]bool{}
	}
	for _, l := range old.lines {
		if inWindow(l.id, window) {
			before = append(before, l)
		} else {
			next.lines = append(next.lines, l)
			next.controls[l.id] = old.controls[l.id]
		}
	}
	next.lines = append(next.lines, now.lines...)
	for id, words := range now.controls {
		next.controls[id] = words
	}
	s.apps[key] = next
	return before, fresh && len(before) > 0
}

func (c *onComputer) show(app string, lines []outlineLine) {
	c.p.seen.mu.Lock()
	defer c.p.seen.mu.Unlock()
	entry, kept := c.p.seen.apps[c.seenKey(app)]
	if !kept {
		return
	}
	for _, l := range lines {
		entry.shown[l.id] = true
	}
}

func (c *onComputer) neverShown(app string, lines []outlineLine) (n int) {
	c.p.seen.mu.Lock()
	defer c.p.seen.mu.Unlock()
	for _, l := range lines {
		if !c.p.seen.apps[c.seenKey(app)].shown[l.id] {
			n++
		}
	}
	return n
}

func (c *onComputer) control(app, id string) string {
	c.p.seen.mu.Lock()
	defer c.p.seen.mu.Unlock()
	return c.p.seen.apps[c.seenKey(app)].controls[id]
}

func (o outline) head() string {
	if o.windows == 0 {
		return o.app + " has no open window."
	}
	return fmt.Sprintf("%s, %d window(s).", o.app, o.windows)
}

const howToSeeMore = "See one part with inside (its id), or everything with full: true."

func (o outline) whole(limit int) (mixed, []outlineLine) {
	parts, sizes := o.byWindow()
	share := fairShare(sizes, limit)
	var b strings.Builder
	var shown []outlineLine
	b.WriteString(o.head())
	put := func(lines []outlineLine) {
		for _, l := range lines {
			b.WriteString("\n" + l.text)
		}
		shown = append(shown, lines...)
	}
	for i, part := range parts {
		if sizes[i] <= share || len(part) == 1 {
			put(part)
			continue
		}
		from, to := middleOf(part, share)
		put(part[:from])
		b.WriteString("\n" + leftOut(part[from:to], share))
		put(part[to:])
	}
	m := mixed{theirs: b.String()}
	if left := len(o.lines) - len(shown); left > 0 {
		m.own = fmt.Sprintf("%d elements are left out below. %s", left, howToSeeMore)
	}
	if o.cut {
		m.own = joined(m.own, "The app has more elements than were read. Look at one window (window) or one part (inside) to see more.")
	}
	return m, shown
}

func (o outline) byWindow() (parts [][]outlineLine, sizes []int) {
	last := ""
	for _, l := range o.lines {
		top, _, _ := strings.Cut(l.id, ".")
		if top[0] == 'm' {
			top = "m"
		}
		if top != last || len(parts) == 0 {
			parts, sizes, last = append(parts, nil), append(sizes, 0), top
		}
		i := len(parts) - 1
		parts[i], sizes[i] = append(parts[i], l), sizes[i]+len(l.text)+1
	}
	return parts, sizes
}

func fairShare(sizes []int, limit int) int {
	sorted := slices.Sorted(slices.Values(sizes))
	for i, size := range sorted {
		if share := limit / (len(sorted) - i); size > share {
			return share
		}
		limit -= size
	}
	return math.MaxInt
}

func middleOf(lines []outlineLine, limit int) (from, to int) {
	from, to = 1, len(lines)
	for used := 0; from < to; from++ {
		if used += len(lines[from].text) + 1; used > limit*3/4 {
			break
		}
	}
	for used := 0; to > from+1; to-- {
		if used += len(lines[to-1].text) + 1; used > limit/4 {
			break
		}
	}
	return from, to
}

func leftOut(rest []outlineLine, share int) string {
	depth := func(l outlineLine) int { return strings.Count(l.id, ".") }
	top := depth(slices.MinFunc(rest, func(a, b outlineLine) int { return depth(a) - depth(b) }))
	var names []string
	for _, l := range rest {
		if depth(l) == top && len(names) < min(6, share/1000) {
			names = append(names, "\n  "+short(strings.TrimSpace(l.text), 70))
		}
	}
	text := fmt.Sprintf("[%d more elements are left out here, %s to %s", len(rest), rest[0].id, rest[len(rest)-1].id)
	if len(names) > 0 {
		text += ", among others:" + strings.Join(names, "")
	}
	return text + "]"
}

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (o outline) since(before []outlineLine) (m mixed, told []outlineLine) {
	was := map[string]string{}
	for _, l := range before {
		was[l.id] = strings.TrimSpace(l.text)
	}
	var out []string
	is := map[string]bool{}
	for _, l := range o.lines {
		is[l.id] = true
		old, had := was[l.id]
		switch now := strings.TrimSpace(l.text); {
		case !had:
			out, told = append(out, "new:     "+now), append(told, l)
		case old != now:
			out, told = append(out, "changed: "+now), append(told, l)
		}
	}
	var gone []string
	for _, l := range before {
		if parent := l.id[:max(0, strings.LastIndex(l.id, "."))]; !is[l.id] && (is[parent] || parent == "") {
			gone = append(gone, l.id)
		}
	}
	if len(gone) > 0 {
		out = append(out, "gone, with what was inside: "+strings.Join(gone, ", "))
	}
	if len(out) == 0 {
		return mixed{"Nothing changed since you last looked.", o.head()}, nil
	}
	return mixed{"Below is what changed since you last looked (the rest is as before; full: true shows everything).", o.head() + "\n" + strings.Join(out, "\n")}, told
}

func (c *onComputer) news(app string, window *int, o outline) mixed {
	before, known := c.remember(app, window, o)
	whole, all := o.whole(outlineLimit)
	if known {
		changes, told := o.since(before)
		unseen := c.neverShown(app, o.lines) - c.neverShown(app, told)
		if unseen > 0 {
			changes.own = joined(changes.own, fmt.Sprintf("%d elements were never shown to you. %s", unseen, howToSeeMore))
		}
		if (unseen == 0 || len(all) < len(o.lines)) && (changes.size() < 200 || changes.size()*2 < whole.size()) {
			c.show(app, told)
			return changes
		}
	}
	c.show(app, all)
	return whole
}

func (c *onComputer) whole(app string, o outline) mixed {
	m, shown := o.whole(fullOutlineLimit)
	c.show(app, shown)
	return m
}

func (p *Provider) computerLook(ctx context.Context, call tools.Call) (tools.Result, error) {
	raw, reason := takeReason(call.Args)
	look, err := approvals.ParseComputerLook(raw)
	if err != nil {
		return tools.Error("Nothing was read: " + err.Error() + "."), nil
	}
	c, err := p.computerOf(ctx, call, look.Device)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	look.Device = p.nameOf(ctx, c, look.Device)
	call.Args = domain.MustJSON(look)
	req := approvals.RequestFor(call, c.at.Turn)
	req.Reason, req.Preview = reason, look.Preview()
	req.Title = upperFirst(approvals.Summary(req))
	if d := p.Approvals.Check(ctx, req); !d.Allowed {
		return tools.Error(d.Refused("nothing was read")), nil
	}
	return c.look(ctx, look), nil
}

func (p *Provider) nameOf(ctx context.Context, c onComputer, asked string) string {
	if ds, err := p.Computer.Devices(ctx); asked == "" && err == nil && len(ds) < 2 {
		return ""
	}
	return c.dev.Name
}

func (c *onComputer) look(ctx context.Context, l approvals.ComputerLook) tools.Result {
	if l.App == "" {
		raw, err := c.do(ctx, "screenshot", map[string]any{}, 0)
		if err != nil {
			return c.failed(ctx, err, "The screen")
		}
		m, picture := computerResult("screenshot", raw, c.hide)
		return c.answer(ctx, m, "The screen", picture...)
	}
	var m mixed
	var picture []tools.Content
	if l.Show != approvals.ShowPicture {
		nodes := usualNodes
		if l.Full || l.Inside != "" {
			nodes = mostNodes
		}
		o, err := c.read(ctx, l.App, l.Window, nodes)
		if err != nil {
			return c.failed(ctx, err, "A window")
		}
		switch {
		case l.Inside != "":
			c.remember(l.App, l.Window, o)
			part := o
			part.lines = slices.DeleteFunc(slices.Clone(o.lines), func(x outlineLine) bool { return x.id != l.Inside && !strings.HasPrefix(x.id, l.Inside+".") })
			if len(part.lines) == 0 {
				return tools.Error("There is no " + l.Inside + " in the window now. Look again without inside.")
			}
			m = c.whole(l.App, part)
		case l.Full:
			c.remember(l.App, l.Window, o)
			m = c.whole(l.App, o)
		default:
			m = c.news(l.App, l.Window, o)
		}
	}
	if l.Show != approvals.ShowOutline {
		args := map[string]any{"app": l.App}
		if l.Window != nil {
			args["window"] = *l.Window
		}
		raw, err := c.do(ctx, "window_screenshot", args, 0)
		var more mixed
		switch {
		case err == nil:
			more, picture = computerResult("window_screenshot", raw, c.hide)
		case l.Show == approvals.ShowPicture:
			return c.failed(ctx, err, "A window")
		default:
			more = c.reason(err)
			more.own = "There is no picture: " + more.own
		}
		m = m.and(more)
	}
	return c.answer(ctx, m, "A window", picture...)
}
