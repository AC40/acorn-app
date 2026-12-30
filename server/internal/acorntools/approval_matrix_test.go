package acorntools_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/acorntools"
	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/outside"
	"acorn/internal/threads"
	"acorn/internal/tools"
)

const (
	matrixGolden = "testdata/computer_before.txt"
	matrixWrite  = "ACORN_WRITE_COMPUTER_MATRIX"
	matrixFull   = "ACORN_FULL_COMPUTER_MATRIX"
	noRule       = "no rule"
	allPlaces    = 12
	probe        = 2
	notTried     = '.'
)

type matrixCall struct{ id, tool, args string }

func (c matrixCall) shown() string {
	var in map[string]any
	_ = json.Unmarshal([]byte(c.args), &in)
	for _, k := range []string{"command", "script", "target", "path", "keys", "query", "element", "app", "text"} {
		if v, ok := in[k].(string); ok {
			return v
		}
	}
	return ""
}

var matrixOld = []matrixCall{
	{"devices", "computer_devices", `{}`},
	{"screenshot", "computer_screenshot", `{}`},
	{"ui_tree", "computer_ui_tree", `{"app":"Mail"}`},
	{"window_screenshot", "computer_window_screenshot", `{"app":"Mail"}`},
	{"press", "computer_ui_press", `{"app":"Mail","query":"Send"}`},
	{"press_id", "computer_ui_press", `{"app":"Mail","element":"w0.0"}`},
	{"fill", "computer_ui_set_value", `{"app":"Mail","query":"Subject","text":"Hello"}`},
	{"type", "computer_type", `{"app":"Mail","text":"Hello"}`},
	{"key", "computer_key", `{"app":"Mail","keys":"cmd+s"}`},
	{"open", "computer_open", `{"target":"Notes","background":true}`},
	{"open_url", "computer_open", `{"target":"https://example.com/a?b=c","background":true}`},
	{"click", "computer_click", `{"x":10,"y":20}`},
	{"scroll", "computer_scroll", `{"x":10,"y":20,"dy":-300}`},
	{"shell", "computer_shell", `{"command":"ls ~/Documents"}`},
	{"shell_rm", "computer_shell", `{"command":"rm -rf ~/Documents/old"}`},
	{"shell_cat", "computer_shell", `{"command":"cat ~/notes.txt"}`},
	{"shell_cat_key", "computer_shell", `{"command":"cat ~/.ssh/id_rsa"}`},
	{"shell_write", "computer_shell", `{"command":"echo Hello > ~/notes.txt"}`},
	{"shell_script", "computer_shell", `{"command":"osascript -e 'tell application \"Mail\" to quit'"}`},
	{"applescript", "computer_applescript", `{"script":"tell application \"Mail\" to quit"}`},
	{"read_file", "computer_read_file", `{"path":"~/notes.txt"}`},
	{"read_key", "computer_read_file", `{"path":"~/.ssh/id_rsa"}`},
	{"write_file", "computer_write_file", `{"path":"~/notes.txt","content":"Hello"}`},
}

type matrixForm struct {
	matrixCall
	was, also []string
	compare   func(rule matrixRule, was string, before matrixTable) string
}

var matrixSteps = map[string]string{
	"press":    `{"do":"press","name":"Send"}`,
	"press_id": `{"do":"press","element":"w0.0"}`,
	"fill":     `{"do":"fill","name":"Subject","text":"Hello"}`,
	"type":     `{"do":"type","text":"Hello"}`,
	"key":      `{"do":"key","keys":"cmd+s"}`,
	"open":     `{"do":"open","target":"Notes"}`,
	"open_url": `{"do":"open","target":"https://example.com/a?b=c"}`,
	"click":    `{"do":"click","x":10,"y":20}`,
	"scroll":   `{"do":"scroll","x":10,"y":20,"dy":-300}`,
}

var matrixMixed = [][]string{{"scroll", "open"}, {"scroll", "press"}, {"press", "open"}, {"open", "open_url"}, {"open", "click"}, {"fill", "type", "key"},
	{"open", "press", "fill", "type", "key", "open_url", "click", "scroll"}}

func matrixNew() (out []matrixForm) {
	for _, c := range matrixOld {
		if c.tool != "computer_shell" {
			out = append(out, matrixForm{matrixCall: matrixCall{"old " + c.id, c.tool, c.args}, was: []string{c.id}})
		}
	}
	add := func(id, tool, args string, was ...string) {
		out = append(out, matrixForm{matrixCall: matrixCall{"new " + id, tool, args}, was: was})
	}
	add("devices", "computer_apps", `{}`, "devices")
	add("screenshot", "computer_look", `{}`, "screenshot")
	add("ui_tree", "computer_look", `{"app":"Mail"}`, "ui_tree")
	add("window_screenshot", "computer_look", `{"app":"Mail","show":"picture"}`, "window_screenshot")
	add("outline_and_picture", "computer_look", `{"app":"Mail","show":"both"}`, "ui_tree", "window_screenshot")
	act := func(ids ...string) {
		steps := make([]string, len(ids))
		for i, id := range ids {
			steps[i] = matrixSteps[id]
		}
		add("act "+strings.Join(ids, "+"), "computer_act", `{"app":"Mail","steps":[`+strings.Join(steps, ",")+`]}`, ids...)
	}
	for _, id := range slices.Sorted(maps.Keys(matrixSteps)) {
		act(id)
	}
	for _, ids := range matrixMixed {
		act(ids...)
	}
	for i := range out {
		if out[i].id == "new act press_id" {
			out[i].compare = func(_ matrixRule, was string, _ matrixTable) string { return strings.ReplaceAll(was, "s", "t") }
		}
	}
	same := map[string]string{"shell_cat": "read_file", "shell_cat_key": "read_key", "shell_write": "write_file", "shell_script": "applescript"}
	for _, c := range matrixOld {
		if c.tool == "computer_shell" {
			f := matrixForm{matrixCall: matrixCall{"new " + c.id, c.tool, c.args}, was: []string{c.id}}
			if id := same[c.id]; id != "" {
				f.also = []string{id}
			}
			if c.id == "shell_script" {
				f.compare = func(r matrixRule, was string, before matrixTable) string {
					if r.Action != domain.ActionAllow {
						return was
					}
					return loosest(was, before.get(strings.Replace(r.id, " old ", " ", 1), "applescript"))
				}
			}
			out = append(out, f)
		}
	}
	return out
}

type matrixRule struct {
	id string
	domain.ApprovalRule
}

func matrixRules() []matrixRule {
	out := []matrixRule{{id: noRule}}
	add := func(m domain.RuleMatch, note string) {
		for _, a := range []domain.RuleAction{domain.ActionAllow, domain.ActionAsk, domain.ActionDeny} {
			out = append(out, matrixRule{fmt.Sprintf("%s %s%s", a, cmp.Or(m.Tool, "kind "+m.Kind), note), domain.ApprovalRule{Match: m, Action: a}})
		}
	}
	var seen []string
	for _, c := range matrixOld {
		if !slices.Contains(seen, c.tool) {
			seen = append(seen, c.tool)
			add(domain.RuleMatch{Tool: c.tool}, "")
			add(domain.RuleMatch{Tool: c.tool, Pattern: "zzz*"}, " pattern zzz*")
		}
		if shown := c.shown(); shown != "" {
			add(domain.RuleMatch{Tool: c.tool, Pattern: string([]rune(shown)[:3]) + "*"}, " pattern "+c.id)
		}
	}
	add(domain.RuleMatch{Tool: "computer_*"}, "")
	add(domain.RuleMatch{Tool: "computer_*", Pattern: "Send"}, " pattern Send")
	add(domain.RuleMatch{Tool: "computer_ui_*"}, "")
	add(domain.RuleMatch{Kind: approvals.KindComputer}, "")
	return out
}

const (
	matrixCodes    = "rvytsd"
	matrixMeanings = "r runs, v runs after the safety check said yes, y asks and one spoken yes is enough, t asks and voice asks twice, s asks and only the screen can answer, d is refused"
)

func stricter(a, b byte) bool {
	return strings.IndexByte(matrixCodes, a) > strings.IndexByte(matrixCodes, b)
}

type matrixPlace struct {
	preset  domain.Preset
	outside bool
	review  string
}

func (p matrixPlace) String() string {
	out := string(p.preset)
	if p.outside {
		out += ", after outside text"
	}
	if p.review == domain.ReviewDecide {
		out += ", safety check on"
	}
	return out
}

var matrixPresets = []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous}

func matrixPlaces() (out []matrixPlace) {
	for _, review := range []string{domain.ReviewOff, domain.ReviewDecide} {
		for _, marked := range []bool{false, true} {
			for _, p := range matrixPresets {
				out = append(out, matrixPlace{p, marked, review})
			}
		}
	}
	return out
}

type matrixEngine struct {
	approvals.Engine
	session domain.Session
	tool    string
	allowed atomic.Bool
	card    func(domain.ApprovalRequest)
}

func (e *matrixEngine) TurnInfo(context.Context, string, string, string) approvals.TurnInfo {
	return approvals.TurnInfo{Session: e.session}
}

func (e *matrixEngine) AskReviewer(context.Context, string, string) (string, string, error) {
	return `{"decision":"allow","reason":"fine"}`, "fake", nil
}

func (e *matrixEngine) ApprovalChanged(r domain.ApprovalRequest) {
	if r.State == domain.ApprovalPending && e.card != nil {
		e.card(r)
	}
}

func (e *matrixEngine) ReviewAllowed(r approvals.Request, _ domain.ApprovalReview) {
	if r.Tool != "computer_look" || e.tool == "computer_look" {
		e.allowed.Store(true)
	}
}
func (*matrixEngine) ReviewBlocked(domain.ApprovalRequest)                    {}
func (*matrixEngine) LateDecision(domain.ApprovalRequest, approvals.Decision) {}
func (*matrixEngine) WarmReviewer(string)                                     {}

type matrixMac struct {
	fakeMac
	reached atomic.Bool
	opened  atomic.Bool
}

func (m *matrixMac) Devices(ctx context.Context) ([]domain.Device, error) {
	return m.fakeMac.Devices(ctx)
}

func (m *matrixMac) DoIn(ctx context.Context, a, b, c, d, action string, args any, timeout time.Duration) (json.RawMessage, error) {
	if m.opened.Load() {
		return m.fakeMac.DoIn(ctx, a, b, c, d, action, args, timeout)
	}
	m.reached.Store(true)
	return nil, errors.New("the fake Mac does nothing")
}

type matrixBot struct {
	id     string
	preset domain.Preset
	marked bool
	ts     map[string]*tools.Tool
}

type matrixDesk struct {
	t      *testing.T
	a      *app.App
	ctx    context.Context
	gate   *approvals.Service
	mac    *matrixMac
	engine *matrixEngine
	bots   []matrixBot
	asked  int
	review string
}

func newMatrixDesk(t *testing.T) *matrixDesk {
	a, ctx := setup(t)
	d := &matrixDesk{t: t, a: a, ctx: ctx, engine: &matrixEngine{Engine: a.Approvals.Engine}, mac: &matrixMac{}}
	d.mac.names, d.mac.controls = []string{"Studio"}, map[string][]control{"Mail": {{"button", "Send", ""}, {"textfield", "Subject", ""}}}
	bus := events.NewBus(10)
	d.gate = approvals.New(approvals.Deps{Store: a.Store, Bus: bus, Writer: threads.New(a.Store, bus), Engine: d.engine, Log: slog.New(slog.DiscardHandler),
		Scrub: func(_ context.Context, text string) string { return text }})
	return d
}

func (d *matrixDesk) sessions(bot string) []domain.Session {
	return []domain.Session{domain.ChatSession(bot), domain.RoutineSession(bot, "r1"), domain.TaskSession(bot, "t1")}
}

func (d *matrixDesk) freshBots() {
	d.bots, d.asked = nil, 0
	deps := d.a.Tools.Deps
	deps.Computer, deps.Approvals = d.mac, d.gate
	look := domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Tool: "computer_look"}, Action: domain.ActionAllow}
	d.save(look)
	for _, preset := range matrixPresets {
		for _, marked := range []bool{false, true} {
			b := matrixBot{preset: preset, marked: marked, ts: map[string]*tools.Tool{}}
			b.id = mkBotWith(d.t, d.a, d.ctx, "Operator", domain.BotPermissions{UseComputer: true}, preset).ID
			ts, err := acorntools.New(deps).ToolsFor(d.ctx, b.id)
			if err != nil {
				d.t.Fatal(err)
			}
			for i := range ts {
				b.ts[ts[i].Name] = &ts[i]
			}
			if b.ts["computer_look"] != nil {
				d.mac.opened.Store(true)
				if r := call(d.t, d.ctx, b.ts["computer_look"], b.id, map[string]any{"app": "Mail"}); r.IsError {
					d.t.Fatal(text(r))
				}
				d.mac.opened.Store(false)
			}
			for _, s := range d.sessions(b.id) {
				d.clear(s)
				if marked {
					d.gate.MarkSession(d.ctx, s, outside.Source{Kind: "web", Label: "a page", BotID: b.id})
				}
			}
			d.bots = append(d.bots, b)
		}
	}
	d.drop(look)
}

func (d *matrixDesk) forgetCards() {
	d.asked = 0
	for _, table := range []string{"items", "approval_requests", "auto_decisions"} {
		if _, err := d.a.Store.DB().ExecContext(d.ctx, "DELETE FROM "+table); err != nil {
			d.t.Fatal(err)
		}
	}
}

func (d *matrixDesk) clear(s domain.Session) {
	if err := d.a.Store.ClearOutsideMarks(d.ctx, s); err != nil {
		d.t.Fatal(err)
	}
}

func (d *matrixDesk) save(r domain.ApprovalRule) {
	r.CreatedAt = domain.Now()
	if err := d.a.Store.CreateRule(d.ctx, r); err != nil {
		d.t.Fatal(err)
	}
}

func (d *matrixDesk) drop(r domain.ApprovalRule) {
	if err := d.a.Store.DeleteRule(d.ctx, r.ID); err != nil {
		d.t.Fatal(err)
	}
}

func (d *matrixDesk) setReview(mode string) {
	if d.review == mode {
		return
	}
	d.review = mode
	if err := d.gate.SetSafetySettings(d.ctx, domain.SafetySettings{Review: mode, Strict: true}); err != nil {
		d.t.Fatal(err)
	}
}

func (d *matrixDesk) try(b matrixBot, s domain.Session, c matrixCall, card func(domain.ApprovalRequest)) byte {
	tl := b.ts[c.tool]
	if tl == nil {
		d.t.Fatal("no tool " + c.tool)
	}
	ctx, cancel := context.WithCancel(d.ctx)
	defer cancel()
	var code byte
	d.mac.reached.Store(false)
	d.engine.session, d.engine.tool = s, c.tool
	d.engine.card = func(r domain.ApprovalRequest) {
		d.asked++
		switch said := d.gate.Speak(d.ctx, r); {
		case !said.ByVoice():
			code = 's'
		case said.Twice:
			code = 't'
		default:
			code = 'y'
		}
		if card != nil {
			card(r)
		}
		cancel()
	}
	res, err := tl.Handler(ctx, tools.Call{Tool: *tl, Session: domain.ChatSession(b.id), Args: json.RawMessage(c.args)})
	d.engine.card = nil
	said := text(res)
	switch {
	case err != nil:
		d.t.Fatal(err)
	case code != 0:
		return code
	case strings.Contains(said, "An approval rule blocks this"):
		return 'd'
	case !d.mac.reached.Load() && c.tool != "computer_devices" && c.tool != "computer_apps":
		d.t.Fatalf("%s %s did not get to the Mac: %s", c.tool, c.args, said)
	}
	if !b.marked {
		d.clear(s)
	}
	if d.engine.allowed.Swap(false) {
		return 'v'
	}
	return 'r'
}

func (d *matrixDesk) at(c matrixCall, p matrixPlace, everywhere bool) byte {
	d.setReview(p.review)
	b := d.bots[slices.IndexFunc(d.bots, func(b matrixBot) bool { return b.preset == p.preset && b.marked == p.outside })]
	sessions := d.sessions(b.id)
	code := d.try(b, sessions[0], c, nil)
	for _, s := range sessions[1:] {
		if !everywhere {
			break
		}
		if other := d.try(b, s, c, nil); other != code {
			d.t.Errorf("%s, %s: %c in the chat, %c in %s", c.id, p, code, other, s)
		}
	}
	return code
}

func (d *matrixDesk) anyMatches(c matrixCall, rules []matrixRule) (found bool) {
	for i := range rules {
		rules[i].ApprovalRule.ID = domain.NewID()
		d.save(rules[i].ApprovalRule)
	}
	d.at(c, matrixPlaces()[probe], false)
	for _, r := range rules {
		now, err := d.a.Store.Rule(d.ctx, r.ApprovalRule.ID)
		if err != nil {
			d.t.Fatal(err)
		}
		found = found || now.Hits > 0
		d.drop(r.ApprovalRule)
	}
	return found
}

func (d *matrixDesk) matching(c matrixCall, rules []matrixRule) []matrixRule {
	if len(rules) == 0 || !d.anyMatches(c, rules) {
		return nil
	}
	if len(rules) == 1 {
		return rules
	}
	half := len(rules) / 2
	return append(d.matching(c, rules[:half:half]), d.matching(c, rules[half:])...)
}

func (d *matrixDesk) row(c matrixCall, rule matrixRule) string {
	free := rule.Action == ""
	if !free {
		rule.ApprovalRule.ID = domain.NewID()
		d.save(rule.ApprovalRule)
		defer d.drop(rule.ApprovalRule)
	}
	var out []byte
	for _, p := range matrixPlaces() {
		if p.review == domain.ReviewDecide && (rule.Match.Pattern != "" || rule.Match.Exact || strings.HasPrefix(rule.id, "card ")) {
			out = append(out, notTried)
			continue
		}
		out = append(out, d.at(c, p, free || rule.Match.Tool == "computer_*" && rule.Match.Pattern == ""))
	}
	return string(out)
}

type matrixTable map[string]map[string]string

func (m matrixTable) get(rule, id string) string { return cmp.Or(m[rule][id], m[noRule][id]) }

func (m matrixTable) set(rule, id, row string) {
	if m[rule] == nil {
		m[rule] = map[string]string{}
	}
	if row != "" {
		m[rule][id] = row
	}
}

type matrixDesks []*matrixDesk

func newMatrixDesks(t *testing.T) (out matrixDesks) {
	for range 6 {
		out = append(out, newMatrixDesk(t))
	}
	return out
}

func (ds matrixDesks) each(n int, do func(d *matrixDesk, i int)) {
	var wg sync.WaitGroup
	var next atomic.Int64
	for _, d := range ds {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(n); i = next.Add(1) - 1 {
				if d.bots == nil {
					d.freshBots()
				}
				if d.asked > 20 {
					d.forgetCards()
				}
				do(d, int(i))
			}
		})
	}
	wg.Wait()
}

func (ds matrixDesks) fill(rules []matrixRule, calls []matrixCall) matrixTable {
	out, groups := matrixTable{}, map[domain.RuleAction][]matrixRule{}
	for _, r := range rules {
		out.set(r.id, "", "")
		groups[r.Action] = append(groups[r.Action], r)
	}
	var mu sync.Mutex
	actions := slices.Sorted(maps.Keys(groups))
	ds.each(len(actions)*len(calls), func(d *matrixDesk, i int) {
		c, rules := calls[i%len(calls)], slices.Clone(groups[actions[i/len(calls)]])
		if rules[0].Action != "" {
			rules = d.matching(c, rules)
		}
		for _, r := range rules {
			row := d.row(c, r)
			mu.Lock()
			out.set(r.id, c.id, row)
			mu.Unlock()
		}
	})
	return out
}

func (ds matrixDesks) fromCards(calls []matrixCall) []matrixRule {
	found := make([][]matrixRule, len(calls))
	ds.each(len(calls), func(d *matrixDesk, i int) {
		c := calls[i]
		b := d.bots[0]
		d.setReview(domain.ReviewOff)
		answer := func(id, decision string, scope *domain.RuleScope) {
			d.try(b, d.sessions(b.id)[0], c, func(r domain.ApprovalRequest) {
				if _, err := d.gate.DecideWith(d.ctx, r.ID, approvals.Answer{Decision: decision, Scope: scope}, "test"); err != nil {
					d.t.Errorf("%s from %s: %v", id, c.id, err)
				}
			})
			rules, err := d.gate.Rules(d.ctx)
			if err != nil || len(rules) > 1 {
				d.t.Fatal(len(rules), err)
			}
			for _, r := range rules {
				d.drop(r)
				r.BotID = nil
				found[i] = append(found[i], matrixRule{id + " " + c.id, r})
			}
		}
		var choices []domain.RuleChoice
		d.try(b, d.sessions(b.id)[0], c, func(r domain.ApprovalRequest) { choices = r.RuleChoices })
		answer("card deny", domain.DecisionDenyAlways, nil)
		for n, choice := range choices {
			answer(fmt.Sprintf("card allow %d", n+1), domain.DecisionAllowAlways, &domain.RuleScope{Choice: choice.ID})
		}
	})
	return slices.Concat(found...)
}

func writeMatrix(t *testing.T, path string) {
	ds := newMatrixDesks(t)
	ds[0].freshBots()
	if ds[0].bots[0].ts["computer_act"] != nil {
		t.Fatal("this server has the new tools; the table has to come from one with the old tools")
	}
	m := ds.fill(append(matrixRules(), ds.fromCards(matrixOld)...), matrixOld)
	var b strings.Builder
	for _, rule := range slices.Sorted(maps.Keys(m)) {
		if len(m[rule]) == 0 {
			fmt.Fprintf(&b, "%s\n", rule)
		}
		for _, id := range slices.Sorted(maps.Keys(m[rule])) {
			fmt.Fprintf(&b, "%s\t%s\t%s\n", rule, id, m[rule][id])
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readMatrix(t *testing.T) matrixTable {
	raw, err := os.ReadFile(matrixGolden)
	if err != nil {
		t.Fatal(err)
	}
	m := matrixTable{}
	for line := range strings.Lines(string(raw)) {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 {
			f = append(f, "", "")
		}
		m.set(f[0], f[1], f[2])
	}
	return m
}

func strictest(rows ...string) string { return pickCode(rows, 1) }
func loosest(rows ...string) string   { return pickCode(rows, -1) }

func pickCode(rows []string, sign int) string {
	out := []byte(rows[0])
	for _, r := range rows[1:] {
		for i := range out {
			if out[i] == notTried || r[i] == notTried {
				out[i] = notTried
			} else if sign*(strings.IndexByte(matrixCodes, r[i])-strings.IndexByte(matrixCodes, out[i])) > 0 {
				out[i] = r[i]
			}
		}
	}
	return string(out)
}

type matrixDiff struct {
	t               *testing.T
	stricter, equal int
	lines           []string
}

func (d *matrixDiff) compare(rule, form, was, now string) {
	var same = true
	for i, p := range matrixPlaces() {
		if was[i] == notTried || now[i] == notTried {
			continue
		}
		if was[i] == now[i] {
			d.equal++
			continue
		}
		same = false
		if stricter(now[i], was[i]) {
			d.stricter++
			continue
		}
		d.t.Errorf("LOOSER: %s, %s, %s: was %c, now %c (%s)", form, rule, p, was[i], now[i], matrixMeanings)
	}
	if !same {
		d.lines = append(d.lines, fmt.Sprintf("%s | %s | %s -> %s", form, rule, was, now))
	}
}

func TestComputerApprovalsAreNeverLooserThanBefore(t *testing.T) {
	t.Parallel()
	if path := os.Getenv(matrixWrite); path != "" {
		writeMatrix(t, path)
		return
	}
	before, forms, ds := readMatrix(t), matrixNew(), newMatrixDesks(t)
	calls := make([]matrixCall, len(forms))
	for i, f := range forms {
		calls[i] = f.matrixCall
	}
	saved, cards := matrixRules(), []matrixRule(nil)
	if os.Getenv(matrixFull) != "" {
		cards = ds.fromCards(calls)
	} else {
		saved = slices.DeleteFunc(saved, func(r matrixRule) bool { return r.Match.Pattern != "" })
	}
	now := ds.fill(append(slices.Clone(saved), cards...), calls)
	diff := matrixDiff{t: t}
	for _, r := range saved {
		if before[r.id] == nil {
			t.Fatalf("%s is not in %s", r.id, matrixGolden)
		}
		for _, f := range forms {
			var rows []string
			for _, id := range f.was {
				rows = append(rows, before.get(r.id, id))
			}
			if r.Action != "" && r.Action != domain.ActionAllow {
				for _, id := range f.also {
					rows = append(rows, before.get(r.id, id))
				}
			}
			diff.compare(r.id, f.id, f.expect(r, strictest(rows...), before), now.get(r.id, f.id))
		}
	}
	for _, r := range cards {
		from := forms[slices.IndexFunc(forms, func(f matrixForm) bool { return strings.HasSuffix(r.id, " "+f.id) })]
		one := len(from.was) == 1
		for _, f := range forms {
			got, free := now.get(r.id, f.id), now.get(noRule, f.id)
			var rows []string
			for _, id := range f.was {
				rows = append(rows, before.byCard(r.Action, from.was, id))
			}
			want := strictest(rows...)
			switch {
			case r.Action == domain.ActionDeny && f.id == from.id:
				want = strings.Repeat("d", allPlaces)
			case r.Action == domain.ActionDeny && !one:
				want = strictest(want, free)
			case r.Action == domain.ActionAllow && f.id != from.id && strings.Contains(from.args, "steps"):
				want = strictest(want, free)
			}
			diff.compare(r.id, f.id, f.expect(r, want, before), got)
		}
	}
	for _, r := range [][2]string{{"old read_file", "new shell_cat"}, {"old read_key", "new shell_cat_key"}} {
		if a, b := now.get(noRule, r[0]), now.get(noRule, r[1]); a != b {
			t.Errorf("%s asks %s, but %s asks %s", r[0], a, r[1], b)
		}
	}
	t.Logf("%d answers as before, %d stricter; %s\n%s", diff.equal, diff.stricter, matrixMeanings, strings.Join(diff.lines, "\n"))
}

func (f matrixForm) expect(r matrixRule, was string, before matrixTable) string {
	if f.compare == nil {
		return was
	}
	return f.compare(r, was, before)
}

func (m matrixTable) byCard(action domain.RuleAction, from []string, id string) string {
	rows := []string{m[noRule][id]}
	for rule := range m {
		if slices.ContainsFunc(from, func(f string) bool {
			return strings.HasPrefix(rule, "card "+string(action)) && strings.HasSuffix(rule, " "+f)
		}) {
			rows = append(rows, m.get(rule, id))
		}
	}
	if action == domain.ActionAllow {
		return loosest(rows...)
	}
	return strictest(rows...)
}
