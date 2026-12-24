package approvals

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"

	"acorn/internal/domain"
)

// What a card says in words: what the bot wants to do, what is special about
// it, and why Acorn asks. All of it comes from the tool and its input, never
// from the bot's own description (that is Reason, shown as the bot's words).

// words splits a tool name: "createIssue", "create_issue" → create, issue.
func words(tool string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	rs := []rune(tool)
	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case unicode.IsUpper(r) && i > 0 && unicode.IsLower(rs[i-1]):
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

func toolWords(tool string) string { return strings.Join(words(tool), " ") }

func inputMap(raw json.RawMessage) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

func quoted(s string) string { return "“" + domain.Truncate(oneLine(s), 80) + "”" }

func shortPath(p string) string {
	if m := botHomePath.FindStringSubmatch(p); m != nil {
		return "~" + m[2]
	}
	return p
}

// Summary finishes the sentence "<Bot> wants to …", in plain words.
func Summary(req Request) string {
	in := inputMap(req.Input)
	text := func(k string) string { s, _ := in[k].(string); return strings.TrimSpace(s) }
	about := func(verb, fallback string) string {
		if req.Preview == "" {
			return fallback
		}
		return verb + " " + shortPath(domain.Truncate(oneLine(req.Preview), 120))
	}
	if req.Kind == KindSecret {
		names, command := SecretInput(req.Input)
		what := "the secret " + strings.Join(names, ", ")
		if len(names) > 1 {
			what = "the secrets " + strings.Join(names, ", ")
		}
		if command != "" || req.Server == "acorn" {
			return "use " + what + " in a command"
		}
		return "send " + what + " to " + req.Server
	}
	if req.Kind == KindApple || req.Kind == KindMail {
		return lowerFirst(req.Title) // names the event, contact or person
	}
	if req.Server == "" || req.Server == "acorn" {
		switch req.Tool {
		case "email_send", "email_reply":
			verb := "send an email"
			if req.Tool == "email_reply" {
				verb = "answer an email"
			}
			if s := text("subject"); s != "" {
				return verb + " to " + peopleText(splitPeople(req.Preview)) + ": " + quoted(s)
			}
			return verb + " to " + peopleText(splitPeople(req.Preview))
		case "bot_create":
			return "make a new bot called " + quoted(text("name"))
		case "bot_update":
			return "change the bot " + text("bot")
		case "bot_delete":
			return "delete the bot " + text("bot")
		case "group_create":
			return "make a group chat with " + req.Preview
		case "group_update":
			return "change the group chat " + quoted(text("group"))
		case "routine_create":
			return "make a routine called " + quoted(text("name"))
		case "routine_update":
			return "change a routine"
		case "routine_delete":
			return "delete a routine"
		case "routine_watch_command":
			return "run a command again and again for the routine " + quoted(text("routine"))
		case "page_write":
			return "write the page " + quoted(text("title"))
		case "page_update":
			return "change the page " + quoted(text("name"))
		case "page_delete":
			return "delete the page " + quoted(text("name"))
		case "skill_create":
			return "save a new skill for all bots"
		case "computer_shell":
			return "run a command on your computer"
		case "computer_applescript":
			return "run a script on your computer"
		case "computer_screenshot":
			return "see your screen"
		case "computer_window_screenshot", "computer_ui_tree":
			return "look at " + orElse(text("app"), "a window") + " on your computer"
		case "computer_open":
			return "open " + quoted(text("target")) + " on your computer"
		case "computer_type", "computer_ui_set_value":
			return "type text" + inApp(text("app"))
		case "computer_key":
			return "press " + quoted(text("keys")) + inApp(text("app"))
		case "computer_click", "computer_ui_press":
			if q := text("query"); q != "" {
				return "press " + quoted(q) + inApp(text("app"))
			}
			return "click" + inApp(text("app"))
		case "computer_scroll":
			return "scroll on your computer"
		case "computer_read_file":
			return "read " + text("path") + " on your computer"
		case "computer_write_file":
			return "write " + text("path") + " on your computer"
		}
	}
	switch req.Kind {
	case "execute":
		return "run a command on the server"
	case "edit":
		return about("change the file", "change a file")
	case "delete":
		return about("delete", "delete a file")
	case "move":
		return about("move", "move a file")
	case "read":
		return about("read", "read a file")
	case "fetch":
		if u, err := url.Parse(req.Preview); err == nil && u.Host != "" {
			return "open a page of " + u.Host
		}
		return "open a web page"
	}
	if req.Tool != "" {
		if req.Server != "" && req.Server != "acorn" {
			return "use " + quoted(toolWords(req.Tool)) + " in " + req.Server
		}
		return "use " + quoted(toolWords(req.Tool))
	}
	return ""
}

func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToLower(r[0])
	}
	return string(r)
}

func orElse(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func inApp(app string) string {
	if app == "" {
		return " on your computer"
	}
	return " in " + app
}

// --- why Acorn asks ---

func ruleBecause(r domain.ApprovalRule) *domain.ApprovalBecause {
	name := r.Description
	if name == "" {
		name = "Ask first"
	}
	return &domain.ApprovalBecause{Kind: domain.BecauseRule, RuleID: r.ID, Text: "Your rule " + quoted(name) + " says to ask."}
}

func presetBecause(preset string, req Request) *domain.ApprovalBecause {
	acorn := req.Server == "" || req.Server == "acorn"
	if alwaysAskTools[req.Tool] && acorn {
		text := "Deleting a bot always asks."
		if IsEmailTool(req.Server, req.Tool) {
			text = "An email always asks before it goes out."
		}
		return &domain.ApprovalBecause{Kind: domain.BecauseTool, Text: text}
	}
	if NeedsPerson(req.Kind, req.Tool) {
		text := "Deleting this always asks."
		if SendsText(req.Kind, req.Tool) {
			text = "What goes out in your name always asks."
		}
		return &domain.ApprovalBecause{Kind: domain.BecauseTool, Text: text}
	}
	b := &domain.ApprovalBecause{Kind: domain.BecausePreset, Preset: preset}
	name := map[string]string{domain.PresetCareful: "Careful", domain.PresetBalanced: "Balanced"}[preset]
	switch {
	case req.Kind == "computer":
		b.Text = name + " asks before every action on your own computer."
	case req.Kind == KindSecret:
		b.Text = name + " asks before a secret is used."
	case req.Kind == KindApple:
		b.Text = name + " asks before your calendar, reminders, contacts or notes are changed."
	case req.Kind == KindMail && preset == domain.PresetCareful:
		b.Text = "Careful asks before anything in your mail is changed."
	case req.Kind == KindMail:
		b.Text = name + " asks before mail goes to the bin or to spam."
	case preset == domain.PresetCareful:
		b.Text = "Careful asks before everything that is more than reading."
	case req.Kind == "delete":
		b.Text = name + " asks before something is deleted."
	case !acorn:
		b.Text = name + " asks because " + req.Server + " marks this action as one that can destroy something."
	default:
		b.Text = name + " asks before something is deleted or replaced."
	}
	return b
}

// --- warnings ---

var (
	readVerbs = map[string]bool{"get": true, "list": true, "search": true, "read": true, "find": true, "fetch": true, "query": true, "show": true,
		"describe": true, "count": true, "view": true, "lookup": true, "check": true, "status": true}
	sendVerbs = map[string]bool{"send": true, "reply": true, "forward": true, "invite": true, "share": true, "publish": true, "post": true,
		"tweet": true, "comment": true, "notify": true, "broadcast": true, "message": true}
	costVerbs = map[string]bool{"pay": true, "payment": true, "buy": true, "purchase": true, "checkout": true, "charge": true, "order": true,
		"subscribe": true, "transfer": true, "refund": true, "invoice": true, "payout": true, "book": true, "topup": true}
	writeVerbs = map[string]bool{"create": true, "update": true, "upload": true, "add": true, "set": true, "write": true, "edit": true,
		"insert": true, "submit": true, "push": true, "import": true, "deploy": true, "merge": true, "move": true, "rename": true}
	peopleKeys = []string{"to", "cc", "bcc", "recipient", "recipients", "attendees", "invitees", "emails", "email_addresses", "participants"}
)

// Warnings are the specific things to know before allowing a request.
func Warnings(req Request) []domain.ApprovalWarning {
	var out []domain.ApprovalWarning
	add := func(kind, text string) {
		for _, w := range out {
			if w.Kind == kind {
				return // one warning of a kind is enough
			}
		}
		out = append(out, domain.ApprovalWarning{Kind: kind, Text: text})
	}
	const undo = "Can't be undone"
	switch {
	case req.Kind == KindQuestion, req.Kind == KindSecretRequest:
		return nil
	case req.Kind == KindSecret:
		if _, command := SecretInput(req.Input); command != "" {
			add(domain.WarnSecret, "The command can read the secret")
			commandWarnings(command, add)
		} else if req.Server != "acorn" {
			add(domain.WarnSecret, "The secret goes to "+req.Server)
		}
		return out
	case IsEmailTool(req.Server, req.Tool):
		add(domain.WarnSends, "Sends to "+peopleText(splitPeople(req.Preview)))
		return out
	case req.Kind == KindApple, req.Kind == KindMail:
		switch {
		case SendsText(req.Kind, req.Tool):
			to := "other people"
			if p := peopleIn(req.Input); len(p) > 0 {
				to = peopleText(p)
			}
			add(domain.WarnSends, "Sends to "+to+" in your name")
		case req.Kind == KindMail: // nothing is deleted for good
		case NeedsPerson(req.Kind, req.Tool), req.Destructive != nil && *req.Destructive:
			add(domain.WarnIrreversible, undo)
		}
		return out
	case runsShell(req):
		commandWarnings(orElse(req.Preview, req.Title), add)
		return out
	case req.Server == "" || req.Server == "acorn":
		switch req.Tool {
		case "bot_delete":
			add(domain.WarnIrreversible, "Deletes the bot; you can undo it for 30 days")
		case "routine_delete", "page_delete":
			add(domain.WarnIrreversible, undo)
		case "computer_applescript":
			add(domain.WarnAdmin, "Can control the apps on your computer")
		}
		if req.Kind == "delete" {
			add(domain.WarnIrreversible, undo)
		}
		if req.Kind == "fetch" {
			add(domain.WarnLeaves, "Contacts "+orElse(hostOf(req.Preview), "a website"))
		}
		return out
	}
	// A tool of a connection: its name says what it does.
	ws := words(req.Tool)
	if len(ws) == 0 || readVerbs[ws[0]] || (len(ws) > 1 && readVerbs[ws[1]] && !sendVerbs[ws[0]] && !writeVerbs[ws[0]]) {
		return nil
	}
	has := func(set map[string]bool) bool {
		for _, w := range ws {
			if set[w] {
				return true
			}
		}
		return false
	}
	if removes(req.Tool) {
		add(domain.WarnIrreversible, "May not be undone")
	}
	if has(costVerbs) {
		add(domain.WarnCosts, "Costs money")
	}
	if p := peopleIn(req.Input); len(p) > 0 {
		add(domain.WarnSends, "Sends to "+peopleText(p))
	} else if has(sendVerbs) {
		add(domain.WarnSends, "Other people can see it")
	}
	if has(sendVerbs) || has(writeVerbs) || has(costVerbs) {
		add(domain.WarnLeaves, "Leaves this computer: goes to "+req.Server)
	}
	return out
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return ""
}

func splitPeople(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' })
}

// peopleIn collects the distinct people a tool input names as receivers.
func peopleIn(raw json.RawMessage) []string {
	in := inputMap(raw)
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if k := strings.ToLower(s); s != "" && !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	for _, k := range peopleKeys {
		switch v := in[k].(type) {
		case string:
			for _, p := range splitPeople(v) {
				add(p)
			}
		case []any:
			for _, e := range v {
				switch e := e.(type) {
				case string:
					add(e)
				case map[string]any:
					for _, f := range []string{"email", "address", "name", "id"} {
						if s, ok := e[f].(string); ok && s != "" {
							add(s)
							break
						}
					}
				}
			}
		}
	}
	return out
}

func peopleText(people []string) string {
	switch len(people) {
	case 0:
		return "someone"
	case 1:
		return domain.Truncate(strings.TrimSpace(people[0]), 60)
	}
	return fmt.Sprintf("%d people", len(people))
}

var contactsOthers = map[string]bool{"curl": true, "wget": true, "ssh": true, "scp": true, "sftp": true, "ftp": true, "nc": true, "ncat": true,
	"telnet": true, "gh": true, "http": true, "https": true, "aws": true, "gcloud": true, "az": true, "kubectl": true, "stripe": true, "hcloud": true, "doctl": true}

// commandWarnings reads a shell line. It warns by what it finds and says
// nothing when it finds nothing: no warning is not a promise.
func commandWarnings(line string, add func(kind, text string)) {
	const undo = "Can't be undone"
	parts, _ := SplitCommand(line)
	for _, part := range parts {
		w := strings.Fields(part)
		for len(w) > 0 {
			name := path.Base(w[0])
			if name == "sudo" || name == "doas" {
				add(domain.WarnAdmin, "Runs with administrator rights")
			} else if !strings.Contains(w[0], "=") && !(name == "env" || name == "nohup" || name == "time" || name == "xargs" || name == "exec" || name == "command") {
				break
			}
			w = w[1:]
			for len(w) > 0 && strings.HasPrefix(w[0], "-") {
				w = w[1:]
			}
		}
		if len(w) == 0 {
			continue
		}
		name := path.Base(w[0])
		if inner := scriptIn(name, part); inner != "" {
			commandWarnings(inner, add)
			continue
		}
		has := func(any ...string) bool {
			for _, x := range w[1:] {
				for _, a := range any {
					if x == a {
						return true
					}
				}
			}
			return false
		}
		sub := func(names ...string) bool {
			for _, x := range w[1:] {
				if strings.HasPrefix(x, "-") {
					continue
				}
				for _, n := range names {
					if x == n {
						return true
					}
				}
				return false
			}
			return false
		}
		switch name {
		case "rm", "rmdir", "shred", "dd", "mkfs", "wipefs", "unlink", "truncate", "dropdb":
			add(domain.WarnIrreversible, undo)
		case "find":
			if has("-delete") || has("rm") {
				add(domain.WarnIrreversible, undo)
			}
		case "git":
			switch {
			case sub("push"):
				if has("--force", "-f", "--delete", "--mirror") {
					add(domain.WarnIrreversible, "Replaces what others may have")
				}
				add(domain.WarnLeaves, "Leaves this computer: pushes to a Git server")
			case (sub("reset") && has("--hard")) || (sub("clean") && !has("-n", "--dry-run")) || (sub("checkout", "restore") && has(".", "--")):
				add(domain.WarnIrreversible, "Throws away changes that are not committed")
			}
		case "npm", "pnpm", "yarn", "cargo", "twine", "gem":
			if sub("publish", "upload", "push") {
				add(domain.WarnIrreversible, undo)
				add(domain.WarnLeaves, "Leaves this computer: publishes a package")
			}
		case "docker", "podman":
			if sub("push") {
				add(domain.WarnLeaves, "Leaves this computer: uploads an image")
			}
		case "terraform", "tofu", "pulumi":
			if sub("destroy") {
				add(domain.WarnIrreversible, undo)
			}
			if sub("apply", "up") {
				add(domain.WarnCosts, "May cost money")
			}
		case "rsync":
			for _, x := range w[1:] {
				if !strings.HasPrefix(x, "-") && strings.Contains(x, ":") {
					add(domain.WarnLeaves, "Leaves this computer: copies to or from another machine")
				}
			}
		case "mail", "sendmail", "mutt", "msmtp":
			add(domain.WarnSends, "Sends an email")
		}
		if name == "stripe" || (name == "hcloud" || name == "aws" || name == "gcloud" || name == "doctl") && has("create", "run-instances") {
			add(domain.WarnCosts, "May cost money")
		}
		if contactsOthers[name] {
			text := "Leaves this computer: contacts another server"
			for _, x := range w[1:] {
				if h := hostOf(strings.Trim(x, `'"`)); h != "" {
					text = "Leaves this computer: contacts " + domain.Truncate(h, 60)
					break
				}
			}
			add(domain.WarnLeaves, text)
		}
		up := strings.ToUpper(part)
		if strings.Contains(up, "DROP TABLE") || strings.Contains(up, "DROP DATABASE") || strings.Contains(up, "DELETE FROM") {
			add(domain.WarnIrreversible, undo)
		}
	}
}

// ReasonFrom reads why an agent makes a call from the fields that agents use
// for it: the description of a shell command (Claude), the justification of
// a request (Codex). Only for the agent's own tools: in the input of a
// connection's tool these names mean something else.
func ReasonFrom(input json.RawMessage) string {
	in := inputMap(input)
	for _, k := range []string{"justification", "reason", "description"} {
		switch v := in[k].(type) {
		case string:
			if s := CleanReason(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// CleanReason makes one short line of what a bot gave as its reason.
func CleanReason(s string) string { return domain.Truncate(oneLine(s), 300) }

var shellC = regexp.MustCompile(`(?s)\s-[a-z]*c\s+(.+)$`)

// scriptIn is the script in `sh -c "…"`, else "". It is shorter than the
// command, so reading it again and again ends.
func scriptIn(name, command string) string {
	switch name {
	case "sh", "bash", "zsh", "dash", "ksh":
		if m := shellC.FindStringSubmatch(command); m != nil {
			return strings.Trim(strings.TrimSpace(m[1]), `"'`)
		}
	}
	return ""
}
