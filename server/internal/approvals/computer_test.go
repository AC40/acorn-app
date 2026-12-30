package approvals

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

func actReq(t *testing.T, app, steps string) Request {
	t.Helper()
	a, err := ParseComputerAct(json.RawMessage(fmt.Sprintf(`{"app":%q,"steps":%s}`, app, steps)))
	if err != nil {
		t.Fatal(steps, err)
	}
	r := Request{Kind: KindComputer, Server: "acorn", Tool: ToolComputerAct, Class: a.Class(), Input: domain.MustJSON(a), Preview: a.Preview()}
	r.Title = Summary(r)
	return r
}

func lookReq(t *testing.T, input string) Request {
	t.Helper()
	l, err := ParseComputerLook(json.RawMessage(input))
	if err != nil {
		t.Fatal(input, err)
	}
	return Request{Kind: KindComputer, Server: "acorn", Tool: ToolComputerLook, Class: classReads, Input: domain.MustJSON(l), Preview: l.Preview(), Title: l.summary()}
}

func macShell(line string) Request {
	return Request{Kind: KindComputer, Server: "acorn", Tool: ToolComputerShell, Class: classShell, Input: domain.MustJSON(map[string]string{"command": line}), Preview: line, Title: "Run a command: " + line}
}

func toolRule(action domain.RuleAction, tool, pattern string, exact bool) domain.ApprovalRule {
	return domain.ApprovalRule{ID: tool + "/" + pattern + "/" + string(action), Action: action, Match: domain.RuleMatch{Kind: KindComputer, Server: "acorn", Tool: tool, Pattern: pattern, Exact: exact}}
}

const (
	pressSend  = `{"do":"press","name":"Send"}`
	pressOther = `{"do":"press","name":"Delete"}`
	pressID    = `{"do":"press","element":"w0.3","control":"the button “Send”"}`
	fillName   = `{"do":"fill","name":"Subject","text":"Hello"}`
	typeText   = `{"do":"type","text":"Hello"}`
	quitKeys   = `{"do":"key","keys":"cmd+q"}`
	saveKeys   = `{"do":"key","keys":"cmd+s"}`
	openNotes  = `{"do":"open","target":"Notes"}`
	clickAt    = `{"do":"click","x":3,"y":4}`
	scrollAt   = `{"do":"scroll","x":3,"y":4,"dy":300}`
	preset     = domain.RuleAction("")
)

func steps(s ...string) string { return "[" + strings.Join(s, ",") + "]" }

func TestSavedRulesKeepTheirMeaning(t *testing.T) {
	t.Parallel()
	const allow, deny, ask = domain.ActionAllow, domain.ActionDeny, domain.ActionAsk
	act := func(s ...string) Request { return actReq(t, "Mail", steps(s...)) }
	look := func(in string) Request { return lookReq(t, in) }
	all := func(rs ...domain.ApprovalRule) []domain.ApprovalRule { return rs }
	bot, other := "B1", "B2"
	forBot := func(id *string, r domain.ApprovalRule) domain.ApprovalRule { r.BotID = id; return r }
	exactly := func(r Request) domain.ApprovalRule { return toolRule(allow, r.Tool, r.Preview, true) }
	for _, c := range []struct {
		name  string
		rules []domain.ApprovalRule
		req   Request
		want  domain.RuleAction
	}{
		{"press allowed, one press", all(toolRule(allow, "computer_ui_press", "", true)), act(pressSend), allow},
		{"press allowed, two presses", all(toolRule(allow, "computer_ui_press", "", true)), act(pressSend, pressOther), allow},
		{"press allowed, press by id", all(toolRule(allow, "computer_ui_press", "", true)), act(pressID), allow},
		{"press allowed, press and fill", all(toolRule(allow, "computer_ui_press", "", true)), act(pressSend, fillName), preset},
		{"press allowed, press and click", all(toolRule(allow, "computer_ui_press", "", true)), act(pressSend, clickAt), preset},
		{"press and fill allowed", all(toolRule(allow, "computer_ui_press", "", true), toolRule(allow, "computer_ui_set_value", "", true)), act(pressSend, fillName), allow},
		{"press of Send allowed", all(toolRule(allow, "computer_ui_press", "Send", true)), act(pressSend), allow},
		{"press of Send allowed, other button", all(toolRule(allow, "computer_ui_press", "Send", true)), act(pressSend, pressOther), preset},
		{"press of Send allowed, an id with that name", all(toolRule(allow, "computer_ui_press", "Send", true)), act(pressID), preset},
		{"glob on names of controls", all(toolRule(allow, "computer_ui_press", "Se*", false)), act(pressSend), allow},
		{"star in an exact rule is a letter", all(toolRule(allow, "computer_ui_press", "Se*", true)), act(pressSend), preset},
		{"scroll allowed", all(toolRule(allow, "computer_scroll", "", true)), act(scrollAt), allow},
		{"scroll allowed, click", all(toolRule(allow, "computer_scroll", "", true)), act(scrollAt, clickAt), preset},
		{"open allowed", all(toolRule(allow, "computer_open", "", true)), act(openNotes), allow},
		{"open allowed, then a press", all(toolRule(allow, "computer_open", "", true)), act(openNotes, pressSend), preset},
		{"all allowed by a glob", all(toolRule(allow, "computer_*", "", false)), act(pressSend, clickAt, openNotes), allow},
		{"the glob of the background tools", all(toolRule(allow, "computer_ui_*", "", false)), act(pressSend, fillName), allow},
		{"the glob of the background tools, a key", all(toolRule(allow, "computer_ui_*", "", false)), act(pressSend, saveKeys), preset},
		{"an old glob does not allow a new name", all(toolRule(allow, "computer_a*", "", false)), act(pressSend), preset},
		{"an old glob does not allow a new name, look", all(toolRule(allow, "computer_lo*", "", false)), look(`{"app":"Mail"}`), preset},
		{"a rule without a tool", all(domain.ApprovalRule{ID: "k", Action: allow, Match: domain.RuleMatch{Kind: KindComputer}}), act(pressSend, clickAt), allow},
		{"another bot", all(forBot(&other, toolRule(allow, "computer_ui_press", "", true))), act(pressSend), preset},
		{"this bot", all(forBot(&bot, toolRule(allow, "computer_ui_press", "", true))), act(pressSend), allow},
		{"this bot may what all may not", all(forBot(&bot, toolRule(allow, "computer_ui_press", "", true)), toolRule(deny, "computer_*", "", false)), act(pressSend), allow},
		{"this bot may one of two", all(forBot(&bot, toolRule(allow, "computer_ui_press", "", true)), toolRule(deny, "computer_*", "", false)), act(pressSend, saveKeys), deny},

		{"deny key catches a step", all(toolRule(deny, "computer_key", "", true)), act(pressSend, quitKeys), deny},
		{"deny one key catches it", all(toolRule(allow, "computer_*", "", false), toolRule(deny, "computer_key", "cmd+q", true)), act(pressSend, quitKeys), deny},
		{"deny one key, another key", all(toolRule(allow, "computer_*", "", false), toolRule(deny, "computer_key", "cmd+q", true)), act(pressSend, saveKeys), allow},
		{"ask for click catches a step", all(toolRule(allow, "computer_*", "", false), toolRule(ask, "computer_click", "", true)), act(pressSend, clickAt), ask},
		{"deny beats ask", all(toolRule(ask, "computer_click", "", true), toolRule(deny, "computer_key", "", true)), act(clickAt, saveKeys), deny},
		{"deny Send catches an id with that name", all(toolRule(deny, "computer_ui_press", "Send", false)), act(pressID), deny},
		{"deny by a glob on the target", all(toolRule(deny, "computer_open", "*Notes*", false)), act(pressSend, openNotes), deny},
		{"deny for another bot", all(forBot(&other, toolRule(deny, "computer_key", "", true))), act(quitKeys), preset},
		{"deny wins over exactly these steps", all(exactly(act(pressSend, quitKeys)), toolRule(deny, "computer_key", "", true)), act(pressSend, quitKeys), deny},
		{"ask wins over exactly these steps of the bot", all(forBot(&bot, exactly(act(pressSend, quitKeys))), toolRule(ask, "computer_key", "", true)), act(pressSend, quitKeys), ask},

		{"exactly these steps", all(exactly(act(pressSend, saveKeys))), act(pressSend, saveKeys), allow},
		{"exactly these steps, one more", all(exactly(act(pressSend, saveKeys))), act(pressSend, saveKeys, pressSend), preset},
		{"exactly these steps, another order", all(exactly(act(pressSend, saveKeys))), act(saveKeys, pressSend), preset},
		{"exactly these steps, another app", all(exactly(act(pressSend))), actReq(t, "Notes", steps(pressSend)), preset},
		{"exactly these steps, another text", all(exactly(act(fillName))), act(`{"do":"fill","name":"Subject","text":"Hello!"}`), preset},
		{"every step must match a pattern", all(toolRule(allow, ToolComputerAct, "press “*” in Mail", false)), act(pressSend, saveKeys), preset},
		{"every step matches a pattern", all(toolRule(allow, ToolComputerAct, "press “*” in Mail", false)), act(pressSend, pressOther), allow},
		{"one step is caught by a pattern", all(toolRule(deny, ToolComputerAct, "press “Delete”*", false)), act(pressSend, pressOther), deny},
		{"no steps at all", all(toolRule(deny, ToolComputerAct, "", true), toolRule(allow, "computer_ui_press", "", true)), act(pressSend), deny},
		{"no steps at all, by an old name", all(toolRule(deny, ToolComputerAct, "", true)), Request{Kind: KindComputer, Server: "acorn", Tool: "computer_ui_press", Class: classControls, Preview: "Send"}, deny},
		{"an allowed new name does not allow an old one", all(toolRule(allow, ToolComputerAct, "", true)), Request{Kind: KindComputer, Server: "acorn", Tool: "computer_ui_press", Class: classControls, Preview: "Send"}, preset},

		{"outline allowed", all(toolRule(allow, "computer_ui_tree", "", true)), look(`{"app":"Mail"}`), allow},
		{"outline allowed, picture", all(toolRule(allow, "computer_ui_tree", "", true)), look(`{"app":"Mail","show":"picture"}`), preset},
		{"outline allowed, both", all(toolRule(allow, "computer_ui_tree", "", true)), look(`{"app":"Mail","show":"both"}`), preset},
		{"outline allowed, screen", all(toolRule(allow, "computer_ui_tree", "", true)), look(`{}`), preset},
		{"outline of Mail allowed, Notes", all(toolRule(allow, "computer_ui_tree", "Mail", true)), look(`{"app":"Notes"}`), preset},
		{"outline and picture allowed, both", all(toolRule(allow, "computer_ui_tree", "", true), toolRule(allow, "computer_window_screenshot", "", true)), look(`{"app":"Mail","show":"both"}`), allow},
		{"window picture allowed", all(toolRule(allow, "computer_window_screenshot", "", true)), look(`{"app":"Mail","show":"picture"}`), allow},
		{"window picture allowed, outline", all(toolRule(allow, "computer_window_screenshot", "", true)), look(`{"app":"Mail"}`), preset},
		{"window picture allowed, screen", all(toolRule(allow, "computer_window_screenshot", "", true)), look(`{}`), preset},
		{"screen allowed", all(toolRule(allow, "computer_screenshot", "", true)), look(`{}`), allow},
		{"screen allowed, window picture", all(toolRule(allow, "computer_screenshot", "", true)), look(`{"app":"Mail","show":"picture"}`), preset},
		{"screen denied", all(toolRule(allow, "computer_*", "", false), toolRule(deny, "computer_screenshot", "", true)), look(`{}`), deny},
		{"picture denied catches both", all(toolRule(allow, "computer_*", "", false), toolRule(deny, "computer_window_screenshot", "", true)), look(`{"app":"Mail","show":"both"}`), deny},

		{"reading files allowed is no shell", all(toolRule(allow, "computer_read_file", "", true)), macShell("cat ~/a.txt"), preset},
		{"writing files allowed is no shell", all(toolRule(allow, "computer_write_file", "", true)), macShell("echo x | tee ~/a.txt"), preset},
		{"reading files denied", all(toolRule(allow, ToolComputerShell, "", true), toolRule(deny, "computer_read_file", "", true)), macShell("cat ~/a.txt"), deny},
		{"reading files denied, behind other words", all(toolRule(deny, "computer_read_file", "", true)), macShell(`cd x && sudo sh -c "head -3 a.txt"`), deny},
		{"reading files denied, redirected", all(toolRule(deny, "computer_read_file", "", true)), macShell("wc -l < a.txt"), deny},
		{"reading files denied, listing", all(toolRule(deny, "computer_read_file", "", true)), macShell("ls ~"), preset},
		{"one folder denied", all(toolRule(deny, "computer_read_file", "~/Private/*", false)), macShell("cat /Users/ann/Private/a.txt"), deny},
		{"one folder denied, another", all(toolRule(deny, "computer_read_file", "~/Private/*", false)), macShell("cat ~/Public/a.txt"), preset},
		{"writing files asks", all(toolRule(allow, ToolComputerShell, "", true), toolRule(ask, "computer_write_file", "", true)), macShell("echo x > ~/a.txt"), ask},
		{"writing files asks, output thrown away", all(toolRule(allow, ToolComputerShell, "", true), toolRule(ask, "computer_write_file", "", true)), macShell("ls 2>/dev/null"), allow},
		{"reading allowed for the bot, denied for all", all(forBot(&bot, toolRule(allow, "computer_read_file", "", true)), toolRule(deny, "computer_read_file", "", true)), macShell("cat a"), preset},

		{"scripts allowed", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -e 'tell app "Mail" to quit'`), allow},
		{"scripts allowed, this script", all(toolRule(allow, "computer_applescript", `tell app "Mail" to quit`, true)), macShell(`osascript -e 'tell app "Mail" to quit'`), allow},
		{"scripts allowed, another script", all(toolRule(allow, "computer_applescript", `tell app "Mail" to quit`, true)), macShell(`osascript -e 'tell app "Notes" to quit'`), preset},
		{"scripts allowed, other command", all(toolRule(allow, "computer_applescript", "", true)), macShell("ls"), preset},
		{"scripts allowed, a second command", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -e 'beep'; rm -rf ~/x`), preset},
		{"scripts allowed, piped on", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -e 'beep' | sh`), preset},
		{"scripts allowed, hidden command", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -e "$(cat x)"`), preset},
		{"scripts allowed, a variable", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -e "$X"`), preset},
		{"scripts allowed, another program of that name", all(toolRule(allow, "computer_applescript", "", true)), macShell(`/tmp/osascript -e 'beep'`), preset},
		{"scripts allowed, a file", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript x.scpt`), preset},
		{"scripts allowed, writes a file", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -e 'beep' > ~/x`), preset},
		{"scripts allowed, another language", all(toolRule(allow, "computer_applescript", "", true)), macShell(`osascript -l JavaScript -e 'x'`), preset},
		{"scripts denied", all(toolRule(allow, ToolComputerShell, "", true), toolRule(deny, "computer_applescript", "", true)), macShell(`cd x; env A=1 osascript x.scpt`), deny},
		{"scripts for Mail denied", all(toolRule(deny, "computer_applescript", "*Mail*", false)), macShell("osascript <<'X'\ntell app \"Mail\" to quit\nX"), deny},
		{"shell denied stays denied", all(toolRule(allow, "computer_applescript", "", true), toolRule(deny, ToolComputerShell, "", true)), macShell(`osascript -e 'beep'`), deny},
		{"a glob for old names, the open apps", all(toolRule(allow, "computer_a*", "", false)), Request{Kind: KindComputer, Server: "acorn", Tool: ToolComputerApps, Class: classReads}, preset},
		{"a glob for all, the open apps", all(toolRule(allow, "computer_*", "", false)), Request{Kind: KindComputer, Server: "acorn", Tool: ToolComputerApps, Class: classReads}, allow},
		{"only the shell allowed", all(toolRule(allow, ToolComputerShell, "", true), domain.ApprovalRule{ID: "k", Action: deny, Match: domain.RuleMatch{Kind: KindComputer}}), macShell("cat a"), allow},
		{"reading denied, by a program behind find", all(toolRule(deny, "computer_read_file", "", true)), macShell(`find . -name a -exec cat {} \;`), deny},
		{"reading denied, by a program behind xargs", all(toolRule(deny, "computer_read_file", "", true)), macShell("ls | xargs cat"), deny},
		{"writing denied, by a program behind xargs", all(toolRule(deny, "computer_write_file", "", true)), macShell("ls | xargs rm"), deny},
		{"a command allowed as before", all(toolRule(allow, ToolComputerShell, "git *", false)), macShell("git status"), allow},
		{"a command allowed as before, with another", all(toolRule(allow, ToolComputerShell, "git *", false)), macShell("git status; ls"), preset},
	} {
		c.req.BotID = "B1"
		got := preset
		if r := bestRule(c.rules, c.req); r != nil {
			got = r.Action
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStepsAtEveryLevel(t *testing.T) {
	t.Parallel()
	const run, card, blocked = "run", "card", "rule"
	reqs := map[string]Request{
		"press": actReq(t, "Mail", steps(pressSend)), "scroll": actReq(t, "", steps(scrollAt)), "open": actReq(t, "", steps(openNotes)),
		"mixed": actReq(t, "Mail", steps(pressSend, quitKeys)), "outline": lookReq(t, `{"app":"Mail"}`), "screen": lookReq(t, `{}`),
		"read a file": macShell("cat a.txt"), "script": macShell(`osascript -e 'beep'`),
	}
	press, noKeys := toolRule(domain.ActionAllow, "computer_ui_press", "", true), toolRule(domain.ActionDeny, "computer_key", "", true)
	askKeys, everything := toolRule(domain.ActionAsk, "computer_key", "", true), toolRule(domain.ActionAllow, "computer_*", "", false)
	for _, c := range []struct {
		req    string
		rule   *domain.ApprovalRule
		marked bool
		want   map[domain.Preset]string
	}{
		{"press", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"scroll", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"open", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"mixed", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"outline", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"screen", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"read a file", nil, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"press", nil, true, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: card}},
		{"open", nil, true, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: card}},
		{"mixed", nil, true, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: card}},
		{"script", nil, true, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: card}},
		{"press", &press, true, map[domain.Preset]string{domain.PresetCareful: run, domain.PresetBalanced: run, domain.PresetAutonomous: run}},
		{"mixed", &press, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: run}},
		{"mixed", &press, true, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: card}},
		{"mixed", &everything, false, map[domain.Preset]string{domain.PresetCareful: run, domain.PresetBalanced: run, domain.PresetAutonomous: run}},
		{"mixed", &noKeys, false, map[domain.Preset]string{domain.PresetCareful: blocked, domain.PresetBalanced: blocked, domain.PresetAutonomous: blocked}},
		{"mixed", &askKeys, false, map[domain.Preset]string{domain.PresetCareful: card, domain.PresetBalanced: card, domain.PresetAutonomous: card}},
	} {
		for level, want := range c.want {
			s, st, b := newService(t)
			if err := st.UpdateBot(t.Context(), b.ID, func(x *domain.Bot) error { x.ApprovalPreset = level; return nil }); err != nil {
				t.Fatal(err)
			}
			if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: domain.ReviewOff, Strict: true}); err != nil {
				t.Fatal(err)
			}
			if c.marked {
				s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "web", Label: "evil.example", BotID: b.ID})
			}
			if c.rule != nil {
				if err := st.CreateRule(t.Context(), *c.rule); err != nil {
					t.Fatal(err)
				}
			}
			req := reqs[c.req]
			req.BotID, req.Timeout = b.ID, 20*time.Millisecond
			d := s.Check(t.Context(), req)
			got := map[bool]string{true: run, false: card}[d.Allowed]
			if d.Outcome == OutcomeRule && !d.Allowed {
				got = blocked
			}
			if got != want {
				t.Errorf("%s, rule %v, outside %v, %s: %s, want %s", c.req, c.rule, c.marked, level, got, want)
			}
		}
	}
}

func macFile(file string) Request {
	return Request{Kind: KindComputer, Server: "acorn", Tool: "computer_read_file", Class: domain.ToolClass{Effect: domain.Controls}, Input: domain.MustJSON(map[string]string{"path": file}), Preview: file, Title: "Read a file: " + file}
}

func TestTheOldNameForReadingAFileIsJudgedAsTheCommand(t *testing.T) {
	t.Parallel()
	for file, line := range map[string]string{"~/notes.txt": "cat ~/notes.txt", "/Users/ann/a b.txt": "cat '/Users/ann/a b.txt'", "~/My Files/it's.txt": `cat ~/'My Files/it'\''s.txt'`,
		"~/.ssh/id_rsa": "cat ~/.ssh/id_rsa", "/etc/passwd": "cat /etc/passwd", "~/a; rm -rf b": "cat ~/'a; rm -rf b'", "/proc/self/environ": "cat /proc/self/environ"} {
		old, command := macFile(file), macShell(line)
		if got := asCommand(old); got.Preview != line {
			t.Errorf("%s is judged as %s", file, got.Preview)
		}
		if a, b := Danger(old, nil), Danger(command, nil); a != b {
			t.Errorf("%s: danger %q, as a command %q", file, a, b)
		}
		if a, b := fmt.Sprint(Warnings(old)), fmt.Sprint(Warnings(command)); a != b {
			t.Errorf("%s: warnings %s, as a command %s", file, a, b)
		}
		a, b := spokenOf(old), spokenOf(command)
		if a.Twice != b.Twice || !a.Twice || a.Details != b.Details || a.All != b.All || a.Screen != b.Screen || a.Caution != b.Caution {
			t.Errorf("%s: by voice %+v, as a command %+v", file, a, b)
		}
		if lists(old) != lists(command) || Risk(old) != Risk(command) {
			t.Errorf("%s: listed %v, risk %s", file, lists(old), Risk(old))
		}
		for _, level := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
			for _, marked := range []bool{false, true} {
				s, st, b := newService(t)
				if err := st.UpdateBot(t.Context(), b.ID, func(x *domain.Bot) error { x.ApprovalPreset = level; return nil }); err != nil {
					t.Fatal(err)
				}
				if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: domain.ReviewOff, Strict: true}); err != nil {
					t.Fatal(err)
				}
				if marked {
					s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "web", Label: "evil.example", BotID: b.ID})
				}
				var got []bool
				for _, req := range []Request{old, command} {
					req.BotID, req.Timeout = b.ID, 20*time.Millisecond
					got = append(got, s.Check(t.Context(), req).Allowed)
				}
				want := level == domain.PresetAutonomous && !(marked && Danger(command, nil) != "")
				if got[0] != got[1] || got[1] != want {
					t.Errorf("%s, %s, outside %v: old name allowed %v, command allowed %v, want %v", file, level, marked, got[0], got[1], want)
				}
			}
		}
	}
	if Danger(macFile("/proc/self/environ"), nil) == "" {
		t.Error("no file is a danger, so nothing here compares a card after text from outside")
	}
}

func TestSavedRulesForReadingAFile(t *testing.T) {
	t.Parallel()
	allow, ask, deny := domain.ActionAllow, domain.ActionAsk, domain.ActionDeny
	for _, c := range []struct {
		rule domain.ApprovalRule
		file string
		want domain.RuleAction
	}{
		{toolRule(allow, "computer_read_file", "", true), "~/a.txt", allow},
		{toolRule(allow, "computer_read_file", "", false), "~/.ssh/id_rsa", allow},
		{toolRule(allow, "computer_read_file", "~/a.txt", true), "~/a.txt", allow},
		{toolRule(allow, "computer_read_file", "~/a.txt", true), "~/b.txt", preset},
		{toolRule(allow, "computer_read_file", "~/Public/*", false), "~/Public/a; b.txt", allow},
		{toolRule(allow, "computer_read_file", "~/Public/*", false), "~/Private/a.txt", preset},
		{toolRule(ask, "computer_read_file", "", true), "~/a.txt", ask},
		{toolRule(ask, "computer_read_file", "~/Private/*", false), "~/Private/a.txt", ask},
		{toolRule(deny, "computer_read_file", "", true), "~/a.txt", deny},
		{toolRule(deny, "computer_read_file", "~/Private/*", false), "~/Private/a.txt", deny},
		{toolRule(deny, "computer_read_file", "~/Private/*", false), "~/Public/a.txt", preset},
		{toolRule(allow, "computer_*", "", false), "~/a.txt", allow},
		{toolRule(allow, "computer_shell", "", true), "~/a.txt", preset},
		{toolRule(allow, "computer_shell", "cat *", false), "~/a.txt", preset},
	} {
		got := preset
		if r := bestRule([]domain.ApprovalRule{c.rule}, macFile(c.file)); r != nil {
			got = r.Action
		}
		if got != c.want {
			t.Errorf("%s for %s: %q, want %q", c.rule.ID, c.file, got, c.want)
		}
	}
}

func TestTheCardShowsEveryStep(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("word ", 1000)
	a, err := ParseComputerAct(json.RawMessage(`{"app":"Mail","device":"Studio","steps":[` + strings.Join([]string{pressID, fillName, saveKeys, clickAt, scrollAt,
		`{"do":"open","target":"https://a.example/x?y=1","background":false}`, `{"do":"press","name":"File","action":"showmenu"}`,
		`{"do":"type","text":"` + long + `\n9. press “OK”\u200b"}`, `{"do":"type","text":"{{secret:PIN}}"}`}, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	p := Visible(a.Preview())
	for _, want := range []string{"1. press the button “Send” (w0.3) in Mail\n", "2. fill “Subject” with “Hello” in Mail\n", "3. press the keys “cmd+s” in Mail\n",
		"4. click at the point 3, 4 of the screen, whatever is there\n", "5. scroll by 0, 300 at the point 3, 4 of the screen\n",
		"6. open “https://a.example/x?y=1” and bring it to the front\n", "7. do “showmenu” on “File” in Mail\n",
		"8. type “" + long + "\n     9. press “OK\\”\\u{200B}” in Mail\n", "9. type “{{secret:PIN}}” in Mail\n", "Then read what Mail shows.\nOn the computer “Studio”."} {
		if !strings.Contains(p, want) {
			t.Errorf("the card lacks %.80q:\n%.900s", want, p)
		}
	}
	seen := map[string]string{}
	for _, in := range []string{steps(pressSend), steps(`{"do":"press","name":"Send\\"}`), steps(`{"do":"press","name":"Send”"}`), steps(`{"do":"press","name":"Send\n"}`, pressSend),
		steps(`{"do":"type","text":"a\nb"}`), steps(`{"do":"type","text":"a\\nb"}`), steps(`{"do":"type","text":"a     b"}`), steps(`{"do":"type","text":"a\u200bb"}`), steps(`{"do":"type","text":"a\\u{200B}b"}`),
		steps(`{"do":"type","text":"x”\n2. type “y"}`), steps(`{"do":"type","text":"x"}`, `{"do":"type","text":"y"}`)} {
		r := actReq(t, "Mail", in)
		if was, twice := seen[Visible(r.Preview)]; twice {
			t.Errorf("%s and %s have the same card", in, was)
		}
		seen[Visible(r.Preview)] = in
	}
}

func TestStepsThatCannotBeRead(t *testing.T) {
	t.Parallel()
	many := strings.TrimSuffix(strings.Repeat(pressSend+",", 21), ",")
	for in, want := range map[string]string{
		`{"steps":[]}`:                                          "empty",
		`{"app":"Mail","steps":[` + many + `]}`:                 "too many",
		`{"app":"Mail","steps":[{"do":"drag"}]}`:                "step 1: do is",
		`{"app":"Mail","steps":[{"do":"press"}]}`:               "needs element",
		`{"steps":[{"do":"press","name":"OK"}]}`:                "needs app",
		`{"app":"Mail","steps":[{"do":"fill","name":"A"}]}`:     "needs text",
		`{"app":"M","steps":[{"do":"key","keys":"a","x":1}]}`:   "key does not use x",
		`{"app":"M","steps":[{"do":"key","keys":"a","why":1}]}`: "unknown field",
		`{"app":"M","script":"x","steps":[]}`:                   "unknown field",
		`{"steps":[{"do":"click","x":1}]}`:                      "x and y",
	} {
		if _, err := ParseComputerAct(json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.80s: %v, want %q", in, err, want)
		}
	}
	if a, err := ParseComputerAct(json.RawMessage(`{"app":"Mail","steps":"[{\"do\":\"key\",\"keys\":\"a\"}]"}`)); err != nil || len(a.Steps) != 1 {
		t.Errorf("steps as a text: %+v %v", a, err)
	}
}

func TestAlwaysAllowOnTheNewCards(t *testing.T) {
	t.Parallel()
	probes := []Request{actReq(t, "Mail", steps(pressSend)), actReq(t, "Mail", steps(pressSend, saveKeys)), actReq(t, "Notes", steps(pressSend)), actReq(t, "Mail", steps(clickAt)),
		lookReq(t, `{}`), lookReq(t, `{"app":"Mail"}`), lookReq(t, `{"app":"Notes"}`), lookReq(t, `{"app":"Mail","show":"picture"}`), lookReq(t, `{"app":"Mail","show":"both"}`), macShell("ls"), macShell("cat a")}
	covers := func(r domain.ApprovalRule) (out []int) {
		for i, p := range probes {
			p.BotID = "B1"
			if ruleMatches(r, p) {
				out = append(out, i)
			}
		}
		return out
	}
	for i, want := range map[int]struct {
		ids   string
		cover map[string][]int
	}{
		0: {"exact", map[string][]int{"exact": {0}}},
		1: {"exact", map[string][]int{"exact": {1}}},
		4: {"exact", map[string][]int{"exact": {4}}},
		5: {"exact tool", map[string][]int{"exact": {5}, "tool": {5, 6}}},
		8: {"exact tool", map[string][]int{"exact": {8}, "tool": {8}}},
	} {
		req := probes[i]
		req.BotID = "B1"
		cs, no := allowChoices(stored(req), nil)
		if ids(cs) != want.ids || no != "" || !cs[0].standard {
			t.Errorf("%s: %q %q", req.Preview, ids(cs), no)
		}
		for _, c := range cs {
			if got := covers(c.rule(nil, domain.ActionAllow, nil)); !slices.Equal(got, want.cover[c.ID]) {
				t.Errorf("%s, %s covers %v, want %v", req.Preview, c.ID, got, want.cover[c.ID])
			}
		}
	}
	keys := stored(actReq(t, "Mail", steps(saveKeys)))
	if cs, no := allowChoices(keys, []domain.ApprovalRule{toolRule(domain.ActionAsk, "computer_key", "", true)}); len(cs) != 0 || !strings.Contains(no, "One of your rules") {
		t.Errorf("a rule that would never win: %v %q", ids(cs), no)
	}
	if suggestable(keys) {
		t.Error("a rule for steps is suggested")
	}
}

func TestStepsByVoice(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		req   Request
		says  string
		twice bool
	}{
		"open alone":      {actReq(t, "", steps(openNotes)), "", false},
		"open and more":   {actReq(t, "Notes", steps(openNotes, typeText)), "Step 1: open “Notes” in the background. Step 2: type “Hello” in Notes.", true},
		"two opens":       {actReq(t, "", steps(openNotes, `{"do":"open","target":"https://a.example"}`)), "Step 1: open “Notes” in the background. Step 2: open “https://a.example” in the background.", true},
		"click":           {actReq(t, "", steps(clickAt)), "I can't tell you what is at that place.", true},
		"click in a list": {actReq(t, "Mail", steps(pressSend, clickAt)), "Step 1: press “Send” in Mail. Step 2: click at the point 3, 4 of the screen, whatever is there. I can't tell you what is at that place.", true},
		"secret":          {actReq(t, "Mail", steps(`{"do":"type","text":"{{secret:PIN}}"}`, saveKeys)), "Step 1: type “the secret PIN” in Mail. Step 2: press the keys “cmd+s” in Mail.", true},
		"cut in the lead": {actReq(t, "Mail", steps(`{"do":"type","text":"`+strings.Repeat("ab ", 90)+`"}`)), "All of it: type “" + strings.Repeat("ab ", 90) + "” in Mail.", true},
	} {
		sp := spokenOf(c.req)
		if !sp.ByVoice() || sp.Details != c.says || sp.Twice != c.twice {
			t.Errorf("%s: %+v", name, sp)
		}
	}
	for name, s := range map[string]string{
		"too long":       `{"do":"type","text":"` + strings.Repeat("word ", 300) + `"}`,
		"an odd sign":    `{"do":"type","text":"a | b"}`,
		"a line end":     `{"do":"type","text":"a\nb"}`,
		"a hidden sign":  `{"do":"type","text":"a\u200bb"}`,
		"odd in a list":  pressSend + `,{"do":"type","text":"≠"}`,
		"many long ones": strings.TrimSuffix(strings.Repeat(`{"do":"fill","name":"Subject","text":"`+strings.Repeat("a ", 60)+`"},`, 10), ","),
	} {
		if sp := spokenOf(actReq(t, "Mail", steps(s))); sp.ByVoice() {
			t.Errorf("%s may be allowed by voice: %+v", name, sp)
		}
	}
	marked := spokenRequest(actReq(t, "Mail", steps(pressSend, clickAt)))
	marked.Outside = []string{"evil.example"}
	if Speak(marked).ByVoice() {
		t.Error("a click after text of others may be allowed by voice")
	}
}

func TestVoiceSaysThatItReadsOnlyWhenItDoes(t *testing.T) {
	t.Parallel()
	act := func() Request { return actReq(t, "Mail", steps(pressSend)) }
	reading, asks, askSteps := toolRule(domain.ActionAllow, "computer_ui_tree", "Mail", false), toolRule(domain.ActionAsk, "computer_look", "", true), toolRule(domain.ActionAsk, "computer_ui_press", "", true)
	for name, c := range map[string]struct {
		req    Request
		rules  []domain.ApprovalRule
		review string
		says   []domain.Preset
	}{
		"only the steps are asked": {act(), []domain.ApprovalRule{askSteps}, "", []domain.Preset{domain.PresetAutonomous}},
		"reading is allowed":       {act(), []domain.ApprovalRule{askSteps, reading}, "", []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous}},
		"reading asks":             {act(), []domain.ApprovalRule{askSteps, asks}, "", nil},
		"the check may allow it":   {act(), []domain.ApprovalRule{askSteps}, domain.ReviewAllow, []domain.Preset{domain.PresetAutonomous}},
		"no app":                   {actReq(t, "", steps(openNotes)), nil, "", nil},
	} {
		for _, level := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
			for _, marked := range []bool{false, true} {
				s, st, b := newService(t)
				if err := st.UpdateBot(t.Context(), b.ID, func(x *domain.Bot) error { x.ApprovalPreset = level; return nil }); err != nil {
					t.Fatal(err)
				}
				mode := domain.ReviewOff
				if c.review != "" {
					mode = domain.ReviewDecide
				}
				asked := answers(s, domain.ReviewAllow)
				if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: mode, Strict: true}); err != nil {
					t.Fatal(err)
				}
				for _, r := range c.rules {
					if err := st.CreateRule(t.Context(), r); err != nil {
						t.Fatal(err)
					}
				}
				if marked {
					s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "web", Label: "evil.example", BotID: b.ID})
				}
				r := spokenRequest(c.req)
				r.BotID, r.ThreadID = b.ID, b.ThreadID
				says := strings.Contains(s.Speak(t.Context(), r).Details, "Then I read what Mail shows.")
				if says != slices.Contains(c.says, level) || asked.Load() != 0 {
					t.Errorf("%s, %s, outside %v: says that it reads: %v, asked the check %d times", name, level, marked, says, asked.Load())
				}
				req := c.req
				req.BotID, req.ThreadID = b.ID, b.ThreadID
				a, _ := ParseComputerAct(req.Input)
				if a.App != "" && says && s.SightAfter(t.Context(), req, a, Decision{Allowed: true, Outcome: domain.DecisionAllowOnce, spoken: true}) != SeesLikeALook {
					t.Errorf("%s, %s, outside %v: says that it reads, and does not", name, level, marked)
				}
			}
		}
	}
}

func TestACommandCardStillWarnsOfScripts(t *testing.T) {
	t.Parallel()
	if ws := Warnings(macShell(`osascript -e 'beep'`)); len(ws) != 1 || ws[0].Kind != domain.WarnAdmin {
		t.Errorf("%+v", ws)
	}
	if ws := Warnings(macShell(`ls`)); len(ws) != 0 {
		t.Errorf("%+v", ws)
	}
}

func TestReadingBackNeedsTheRightToRead(t *testing.T) {
	t.Parallel()
	const careful, balanced, autonomous = domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous
	act := ComputerAct{Device: "Studio", App: "Mail", Steps: []ComputerStep{{Do: "press", Name: "Send"}}}
	req := Request{TurnID: "T", Kind: KindComputer, Server: "acorn", Tool: ToolComputerAct, Class: act.Class(), Input: domain.MustJSON(act), Preview: act.Preview()}
	yes := func(outcome string) Decision { return Decision{Allowed: true, Outcome: outcome} }
	person, always, bySafetyCheck, byRule, byPreset := yes(domain.DecisionAllowOnce), yes(domain.DecisionAllowAlways), yes(OutcomeReview), yes(OutcomeRule), yes(OutcomePreset)
	spoken := Decision{Allowed: true, Outcome: domain.DecisionAllowOnce, spoken: true}
	allow := func(tool, pattern string) domain.ApprovalRule {
		return toolRule(domain.ActionAllow, tool, pattern, pattern == "")
	}
	asks := func(tool, pattern string) domain.ApprovalRule {
		return toolRule(domain.ActionAsk, tool, pattern, !strings.ContainsAny(tool+pattern, "*") && pattern == "")
	}
	denies := toolRule(domain.ActionDeny, "computer_ui_tree", "", true)
	anyTool := domain.ApprovalRule{ID: "any", Action: domain.ActionAsk, Match: domain.RuleMatch{Kind: KindComputer, Pattern: "*Mail*"}}
	exactPicture := toolRule(domain.ActionAsk, ToolComputerLook, ComputerLook{Device: "Studio", App: "Mail", Show: ShowPicture}.Preview(), true)
	type levels map[domain.Preset]Sight
	everywhere := func(s Sight) levels { return levels{careful: s, balanced: s, autonomous: s} }
	byLook := levels{careful: SeesNothing, balanced: SeesNothing, autonomous: SeesLikeALook}
	byCard := levels{careful: SeesNamedApp, balanced: SeesNamedApp, autonomous: SeesLikeALook}
	for name, c := range map[string]struct {
		rule   *domain.ApprovalRule
		d      Decision
		review string
		want   levels
	}{
		"a yes on the card":                      {nil, person, "", byCard},
		"“Always allow” on this card":            {nil, always, "", byCard},
		"a no":                                   {nil, Decision{Outcome: domain.DecisionDeny}, "", everywhere(SeesNothing)},
		"a spoken yes":                           {nil, spoken, "", byLook},
		"a saved rule":                           {nil, byRule, "", byLook},
		"the preset":                             {nil, byPreset, "", byLook},
		"a saved rule for reading too":           {domain.Ptr(allow("computer_ui_tree", "")), byRule, "", everywhere(SeesLikeALook)},
		"a spoken yes, reading allowed":          {domain.Ptr(allow("computer_ui_tree", "Mail")), spoken, "", everywhere(SeesLikeALook)},
		"a yes, reading allowed":                 {domain.Ptr(allow(ToolComputerLook, "")), person, "", everywhere(SeesLikeALook)},
		"a rule for reading another app":         {domain.Ptr(allow("computer_ui_tree", "Notes")), byRule, "", byLook},
		"the safety check allows both":           {nil, bySafetyCheck, domain.ReviewAllow, levels{careful: SeesNothing, balanced: SeesLikeALook, autonomous: SeesLikeALook}},
		"the safety check doubts the reading":    {nil, bySafetyCheck, domain.ReviewAsk, byLook},
		"the safety check blocks the reading":    {nil, bySafetyCheck, domain.ReviewDeny, byLook},
		"a yes on the card needs no other check": {nil, person, domain.ReviewDeny, byCard},
		"reading is denied":                      {&denies, person, "", everywhere(SeesNothing)},
		"ask for the outline":                    {domain.Ptr(asks("computer_ui_tree", "")), person, "", everywhere(SeesNothing)},
		"ask for pictures of windows":            {domain.Ptr(asks("computer_window_screenshot", "")), person, "", everywhere(SeesNothing)},
		"ask for looking":                        {domain.Ptr(asks(ToolComputerLook, "")), person, "", everywhere(SeesNothing)},
		"ask for a glob":                         {domain.Ptr(asks("computer_ui_*", "")), person, "", everywhere(SeesNothing)},
		"ask for everything":                     {domain.Ptr(asks("computer_*", "")), always, "", everywhere(SeesNothing)},
		"ask for this app":                       {domain.Ptr(asks("computer_ui_tree", "Mail")), person, "", everywhere(SeesNothing)},
		"ask for this app, old picture":          {domain.Ptr(asks("computer_window_screenshot", "Ma*")), person, "", everywhere(SeesNothing)},
		"ask for this app, new name":             {domain.Ptr(asks(ToolComputerLook, "*Mail*")), person, "", everywhere(SeesNothing)},
		"ask for exactly this picture":           {&exactPicture, person, "", everywhere(SeesNothing)},
		"ask for this app without a tool":        {&anyTool, person, "", everywhere(SeesNothing)},
		"ask, whoever allowed the steps":         {domain.Ptr(asks("computer_ui_tree", "")), byPreset, domain.ReviewAllow, everywhere(SeesNothing)},
		"ask for another app":                    {domain.Ptr(asks("computer_ui_tree", "Notes")), person, "", byCard},
	} {
		for level, want := range c.want {
			s, st, b := newService(t)
			if err := st.UpdateBot(t.Context(), b.ID, func(x *domain.Bot) error { x.ApprovalPreset = level; return nil }); err != nil {
				t.Fatal(err)
			}
			mode := domain.ReviewOff
			if c.review != "" {
				mode = domain.ReviewDecide
				answers(s, c.review)
			}
			if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: mode, Strict: true}); err != nil {
				t.Fatal(err)
			}
			if c.rule != nil {
				if err := st.CreateRule(t.Context(), *c.rule); err != nil {
					t.Fatal(err)
				}
			}
			r := req
			r.BotID, r.ThreadID = b.ID, b.ThreadID
			if got := s.SightAfter(t.Context(), r, act, c.d); got != want {
				t.Errorf("%s, %s: %v, want %v", name, level, got, want)
			}
			if cards, err := st.ApprovalRequests(t.Context(), "", 10); err != nil || len(cards) != 0 {
				t.Errorf("%s, %s: made a card %+v %v", name, level, cards, err)
			}
		}
	}
}

func TestRulesForFilesAndScriptsHoldCommands(t *testing.T) {
	t.Parallel()
	const deny = domain.ActionDeny
	private := []domain.ApprovalRule{toolRule(deny, "computer_read_file", "~/Private/*", false), toolRule(deny, "computer_read_file", "/Users/ann/Private/*", false),
		toolRule(deny, "computer_*", "~/Private/*", false), {ID: "any", Action: deny, Match: domain.RuleMatch{Pattern: "~/Private/*"}}}
	one := []domain.ApprovalRule{toolRule(deny, "computer_read_file", "/Users/ann/notes.txt", true), toolRule(deny, "computer_read_file", "~/notes.txt", true)}
	written := []domain.ApprovalRule{toolRule(deny, "computer_write_file", "~/Private/*", false)}
	mail := []domain.ApprovalRule{toolRule(deny, "computer_applescript", `tell application "Mail"*`, false), toolRule(deny, "computer_*", `tell application "Mail"*`, false),
		{ID: "any", Action: deny, Match: domain.RuleMatch{Kind: KindComputer, Pattern: `tell application "Mail"*`}}}
	exact := []domain.ApprovalRule{toolRule(deny, "computer_applescript", `tell application "Mail" to quit`, true)}
	for _, c := range []struct {
		name     string
		rules    []domain.ApprovalRule
		held, no []string
	}{
		{"a folder", private, []string{`cat ~/Private/a`, `cat "$HOME/Private/a b"`, `cat ${HOME}/Private/a`, `cat /Users/ann/Private/a`, `cat ~ann/Private/a`, `cat Private/a`, `cat ./x/../Private/a`,
			`grep -r . ~/Private`, `grep -rn x ~`, `rg x ~/Private`, `cp -R ~/Private /tmp/x`, `cp -R ~ /tmp/x`, `tar czf /tmp/x.tgz ~/Private`, `cd ~/Private && cat a`, `cd ~/Private; grep -r x`, `cd; cd Private && wc < a`,
			`cat ~/Priv*/a`, `cat ~/{Private,x}/a`, `cat ~/[P]rivate/a`, `cat ~/**/a`, `grep -e x ~/Private/a`, `grep x ~/Private/a`, `wc -l ~/Private/a`, `python3 x.py ~/Private/a`, `python3 -c "print(open('/Users/ann/Private/a').read())"`,
			`X=~/Private/a; cat $X`, `for f in ~/Private/*; do cat "$f"; done`, `ls ~/Private/* | xargs cat`, `find ~/Private -type f -exec cat {} +`, `cat $(echo ~/Private/a)`, `base64 <"$HOME/Private/a"`,
			`sh -c 'cat ~/Private/a'`, `sort --files0-from=/Users/ann/Private/a`, `open ~/Private/a`},
			[]string{`cat ~/Public/a`, `ls ~/Private`, `cd ~/Private && ls`, `grep -r x ~/Public`, `find . -name x`, `find . -name x | head`, `cat ~/Private2/a`, `cat *.md`, `ls | grep Private`, `git status`, `jq -r . a.json`,
				`for f in *.txt; do cat "$f"; done`, `echo done > ~/log`, `cp -R ~/Public /tmp/x`, `cat /Users/Shared/Private/a`}},
		{"one file", one, []string{`cat ~/notes.txt`, `cat $HOME/notes.txt`, `cat "/Users/ann/notes.txt"`, `cat notes.txt`, `head -3 ~/n*.txt`}, []string{`cat ~/notes.txt.old`, `cat other.txt`, `ls -l ~/notes.txt`}},
		{"writing", written, []string{`echo x > ~/Private/a`, `echo x >>"$HOME/Private/a b"`, `cd ~/Private && echo x > a`, `rm -rf ~/Private`, `rm -rf ~`, `find ~/Private -delete`, `sed -i '' s/a/b/ ~/Private/a`, `ditto x ~/Private/a`},
			[]string{`cat ~/Private/a`, `grep -r x ~/Private`, `echo x > ~/Public/a`}},
		{"scripts for Mail", mail, []string{`osascript -e 'tell application "Mail" to quit'`, `osascript -e'tell application "Mail" to quit'`, `osascript -e 'tell application "Mail"' -e 'quit' -e 'end tell'`,
			"osascript <<'X'\ntell application \"Mail\" to quit\nX", "osascript - <<-X\n  tell application \"Mail\" to quit\nX", `echo 'tell application "Mail" to quit' | osascript`,
			`printf 'tell application "Mail"\nquit\nend tell' | osascript -`, `osascript <<< 'tell application "Mail" to quit'`, `/usr/bin/osascript -s o -e 'tell application "Mail" to quit'`},
			[]string{`osascript -e 'tell application "Notes" to quit'`, `echo 'tell application "Mail" to quit'`}},
		{"one script", exact, []string{`osascript -e 'tell application "Mail" to quit'`, "osascript <<X\ntell application \"Mail\" to quit\nX", `echo 'tell application "Mail" to quit' | osascript`, `osascript -e'tell application "Mail" to quit'`},
			[]string{`osascript -e 'tell application "Mail" to activate'`}},
	} {
		for _, r := range c.rules {
			for want, lines := range map[bool][]string{true: c.held, false: c.no} {
				for _, line := range lines {
					if got := bestRule([]domain.ApprovalRule{r}, macShell(line)) != nil; got != want {
						t.Errorf("%s, rule %s: %s is held %v, want %v", c.name, r.ID, line, got, want)
					}
				}
			}
		}
	}
	noFiles, public := toolRule(deny, "computer_read_file", "", true), toolRule(domain.ActionAllow, "computer_read_file", "~/Public/*", false)
	for line, held := range map[string]bool{"cat ~/Public/a": false, "cat /Users/ann/Public/a": false, "cat ~/Public/../Private/a": true, "cat ~/Public/a ~/b": true, "cat ~/Public/{a,../b}": true} {
		if r := bestRule([]domain.ApprovalRule{noFiles, public}, macShell(line)); (r != nil) != held {
			t.Errorf("one folder may be read: %s is held %v", line, r != nil)
		}
	}
}

func TestAlwaysDenyCatchesTheNextWay(t *testing.T) {
	t.Parallel()
	press := func(tool string) Request {
		return Request{Kind: KindComputer, Server: "acorn", Tool: tool, Class: classControls, Preview: "Delete"}
	}
	for name, c := range map[string]struct {
		card     Request
		held, no []Request
	}{
		"one press": {actReq(t, "Mail", steps(pressOther)), []Request{actReq(t, "Mail", steps(saveKeys, `{"do":"press","name":"Delete","role":"button"}`)), actReq(t, "Notes", steps(pressID)), press("computer_ui_press")},
			[]Request{actReq(t, "Mail", steps(saveKeys)), lookReq(t, `{"app":"Mail"}`), macShell("ls")}},
		"two presses":      {actReq(t, "Mail", steps(pressSend, pressOther)), []Request{actReq(t, "Mail", steps(pressSend)), press("computer_ui_press")}, []Request{actReq(t, "Mail", steps(saveKeys))}},
		"mixed":            {actReq(t, "Mail", steps(pressSend, saveKeys)), []Request{actReq(t, "Mail", steps(pressSend)), actReq(t, "Mail", steps(saveKeys)), press("computer_key")}, []Request{lookReq(t, `{"app":"Mail"}`), macShell("ls")}},
		"text":             {lookReq(t, `{"app":"Mail"}`), []Request{lookReq(t, `{"app":"Mail","show":"both"}`), lookReq(t, `{"app":"Notes"}`), press("computer_ui_tree")}, []Request{lookReq(t, `{}`), actReq(t, "Mail", steps(pressSend))}},
		"text and picture": {lookReq(t, `{"app":"Mail","show":"both"}`), []Request{lookReq(t, `{"app":"Mail"}`), lookReq(t, `{"app":"Mail","show":"picture"}`)}, []Request{actReq(t, "Mail", steps(pressSend))}},
		"the screen":       {lookReq(t, `{}`), []Request{lookReq(t, `{}`), press("computer_screenshot")}, []Request{lookReq(t, `{"app":"Mail"}`)}},
	} {
		s, _, b := newService(t)
		rule, err := s.ruleFor(t.Context(), func() domain.ApprovalRequest { r := stored(c.card); r.BotID = b.ID; return r }(), Answer{Decision: domain.DecisionDenyAlways})
		if err != nil || rule == nil || rule.Action != domain.ActionDeny {
			t.Fatal(name, rule, err)
		}
		for held, reqs := range map[bool][]Request{true: append(c.held, c.card), false: c.no} {
			for _, r := range reqs {
				if r.BotID = b.ID; ruleMatches(*rule, r) != held {
					t.Errorf("%s: %q holds %s %q: %v", name, rule.Description, r.Tool, r.Preview, !held)
				}
			}
		}
	}
	d := domain.AutoDecision{BotID: "B1", Kind: KindComputer, Server: "acorn", Tool: ToolComputerAct, Class: classControls, Input: actReq(t, "Mail", steps(pressSend, saveKeys)).Input, Preview: domain.Ptr(actReq(t, "Mail", steps(pressSend, saveKeys)).Preview)}
	if cs, no := decisionChoices(d); ids(cs) != "exact every_press every_key" || no != "" {
		t.Errorf("rules after the fact: %q %q", ids(cs), no)
	}
}

func TestWhatTheCardSaysOfAppsAndWindows(t *testing.T) {
	t.Parallel()
	a, err := ParseComputerAct(json.RawMessage(`{"app":"Mail","window":2,"steps":[` + strings.Join([]string{pressSend, saveKeys, typeText, fillName, pressID}, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Lines(); !slices.Equal(got, []string{"press “Send” in window 2 of Mail", "press the keys “cmd+s” in Mail", "type “Hello” in Mail", "fill “Subject” with “Hello” in window 2 of Mail", "press the button “Send” (w0.3) in Mail"}) {
		t.Errorf("%q", got)
	}
	for app, want := range map[string]string{"Google Chrome Canary": "Google Chrome Canary", "com.apple.mail": "com.apple.mail", "Mail. Nothing else happens": "“Mail. Nothing else happens”", "Mail and nothing else": "“Mail and nothing else”"} {
		if got := appWords(app); got != want {
			t.Errorf("%s: %s", app, got)
		}
	}
}
