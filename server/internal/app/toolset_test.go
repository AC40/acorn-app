package app

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/mcpx"
	"acorn/internal/runtime"
	"acorn/internal/tools"
)

var loadedTools = []string{"ask_user", "attach_file", "memory", "notify_user", "react", "routine_create", "search_history", "secret_request", "skill_read", "task_start"}

const loadedBytes = 20_000

var update = flag.Bool("update", false, "write the tool list of a plain bot anew")

func TestToolsOfAPlainBot(t *testing.T) {
	t.Parallel()
	const file = "testdata/plain_bot_tools.txt"
	a := stopApp(t, t.TempDir(), fakeruntime.Echo)
	defer a.Close()
	bot := must(a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "fake"},
		Permissions: &domain.BotPermissions{Shell: true, Network: true, MessageBots: true}}))(t)
	in := map[string][]string{}
	kinds := []string{"chat", "routine", "task"}
	var out strings.Builder
	for i, s := range []domain.Session{domain.ChatSession(bot.ID), domain.RoutineSession(bot.ID, "r"), domain.TaskSession(bot.ID, "t")} {
		for _, tool := range tools.Listed(must(a.BotTools.ToolsFor(tools.WithCall(t.Context(), tools.Call{Session: s}), bot.ID))(t)) {
			in[tool.Name] = append(in[tool.Name], kinds[i])
			if i == 0 {
				out.WriteString(tool.Name + map[bool]string{true: " (loaded)"}[tool.Always] + "\n")
			}
		}
	}
	got := out.String()
	for name, where := range in {
		if len(where) != len(kinds) {
			got = strings.Replace(got, name, name+" (only in: "+strings.Join(where, ", ")+")", 1)
		}
	}
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want := must(os.ReadFile(file))(t); got != string(want) {
		t.Errorf("a plain bot has other tools than %s says. Each tool costs all bots something. When the change is meant, run: go test ./internal/app -run TestToolsOfAPlainBot -update\n%s", file, got)
	}
}

func TestTheGuideNamesEveryGroupOfTools(t *testing.T) {
	t.Parallel()
	a, bot := appWithEverything(t)
	word := regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)
	group := func(name string) string {
		first, _, _ := strings.Cut(name, "_")
		return cmp.Or(map[string]string{"reminders": "reminder", "bots": "bot", "groups": "group", "skills": "skill", "secrets": "secret"}[first], first)
	}
	inPrompt := map[string]string{"meeting": "Meetings: ", "reminder": "Reminders", "contact": "Contacts", "note": "Notes", "message": "Messages", "location": "Location", "health": "Health"}
	every := map[string]bool{}
	for _, tool := range must(a.BotTools.ToolsFor(t.Context(), bot.ID))(t) {
		every[tool.Name] = true
	}
	for name, s := range map[string]domain.Session{"chat": domain.ChatSession(bot.ID), "routine": domain.RoutineSession(bot.ID, "r"), "task": domain.TaskSession(bot.ID, "t")} {
		prompt := must(a.Engine.SystemPrompt(t.Context(), bot, s))(t)
		listed, named := map[string]bool{}, map[string]bool{}
		for _, w := range word.FindAllString(prompt, -1) {
			named[w] = true
			named[group(w)] = true
		}
		for _, tool := range tools.Listed(must(a.BotTools.ToolsFor(tools.WithCall(t.Context(), tools.Call{Session: s}), bot.ID))(t)) {
			listed[tool.Name] = true
			if g := group(tool.Name); !named[g] && !strings.Contains(prompt, ": "+tool.Name+" ") && !strings.Contains(prompt, cmp.Or(inPrompt[g], g+"_*")) {
				t.Errorf("%s: the prompt does not name the group of %s", name, tool.Name)
			}
		}
		for w := range named {
			if every[w] && !listed[w] {
				t.Errorf("%s: the prompt names %s, which is not listed there", name, w)
			}
		}
	}
}

func TestLoadedTools(t *testing.T) {
	t.Parallel()
	var loaded []string
	size := 0
	for name, tool := range everyTool(t) {
		if tool.Always {
			loaded = append(loaded, name)
			size += len(domain.MustJSON(mcpx.ToMCPTool(tool)))
		}
	}
	if slices.Sort(loaded); !slices.Equal(loaded, loadedTools) {
		t.Errorf("each session loads %v, want %v: a loaded tool costs its whole definition in every session of every bot", loaded, loadedTools)
	}
	if size > loadedBytes {
		t.Errorf("the loaded tools take %d bytes, the limit is %d", size, loadedBytes)
	}
}

func TestALoadedToolAsksAndIsRecorded(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		action  domain.RuleAction
		answer  string
		created int
	}{
		"allowed":           {domain.ActionAllow, "", 1},
		"denied":            {domain.ActionDeny, "", 0},
		"asked and allowed": {domain.ActionAsk, domain.DecisionAllowOnce, 1},
		"asked and denied":  {domain.ActionAsk, domain.DecisionDeny, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			ln := must(net.Listen("tcp", "127.0.0.1:0"))(t)
			addr := ln.Addr().String()
			permitted := make(chan string, 1)
			a := stopApp(t, t.TempDir(), func(ctx context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
				own := r.Config().MCPServers[0]
				if !slices.Contains(own.Loaded, "routine_create") || slices.Contains(own.Loaded, "routine_list") {
					t.Errorf("the session loads %v", own.Loaded)
				}
				server, tool := runtime.MCPTool("mcp_acorn_routine_create", r.Config().MCPServers)
				tc := runtime.ToolCall{ID: "x", Title: tool, Kind: "acorn", Server: server, Tool: tool, Status: "pending"}
				r.Host().Emit(tc)
				permitted <- r.Host().RequestPermission(ctx, runtime.PermissionRequest{ToolCall: tc, Options: []runtime.PermissionOption{{ID: "allow", Kind: "allow_once"}, {ID: "reject", Kind: "reject_once"}}}).OptionID
				cs, err := openTools(addr, r.Config().BotID, r.Config().Env["ACORN_BOT_TOKEN"])
				if err != nil {
					return runtime.TurnResult{}, err
				}
				defer cs.Close()
				res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{"name": "Water", "prompt": "Say it.", "schedule": map[string]any{"type": "interval", "everySeconds": 3600}}})
				if err != nil {
					return runtime.TurnResult{}, err
				}
				r.Host().Emit(runtime.ToolCall{ID: "x", Status: "completed", Output: string(domain.MustJSON(res.Content))})
				r.Say("done")
				return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
			})
			defer a.Close()
			served := make(chan error, 1)
			go func() { served <- a.Serve(ctx, ln) }()
			bot := must(a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}}))(t)
			rule := domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Kind: "acorn", Server: "acorn", Tool: "routine_create"}, Action: c.action, Description: "x", CreatedAt: domain.Now()}
			if err := a.Store.CreateRule(ctx, rule); err != nil {
				t.Fatal(err)
			}
			must(a.Engine.SendUserMessage(ctx, bot.ID, engine.MessageInput{Text: "go"}))(t)
			wait := func(what string, done func() bool) {
				t.Helper()
				for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatalf("no %s", what)
					}
				}
			}
			if c.answer != "" {
				var cards []domain.ApprovalRequest
				wait("card", func() bool {
					cards, _ = a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10)
					return len(cards) > 0
				})
				if cards[0].Server != "acorn" || cards[0].Tool != "routine_create" {
					t.Errorf("the card names %+v", cards[0])
				}
				must(a.Approvals.Decide(ctx, cards[0].ID, c.answer, "", "test"))(t)
			}
			wait("end of the turn", func() bool {
				items, _ := a.Store.ItemsAfter(ctx, bot.ThreadID, 0, 50)
				return slices.ContainsFunc(items, func(i domain.Item) bool { return i.Kind == domain.KindTurnSummary })
			})
			if got := <-permitted; got != "allow" {
				t.Errorf("the agent got %q, although Acorn's own tool checks by itself", got)
			}
			if made := must(a.Store.Routines(ctx, bot.ID))(t); len(made) != c.created {
				t.Errorf("%d routines, want %d", len(made), c.created)
			}
			items := must(a.Store.ItemsAfter(ctx, bot.ThreadID, 0, 50))(t)
			i := slices.IndexFunc(items, func(i domain.Item) bool { return i.Kind == domain.KindToolCall })
			var d domain.ToolCallData
			if i < 0 || json.Unmarshal(items[i].Data, &d) != nil || domain.Deref(d.Server) != "acorn" || domain.Deref(d.Tool) != "routine_create" || strings.HasPrefix(d.Title, "mcp_") {
				t.Errorf("the call is recorded as %+v", d)
			}
			stop()
			<-served
		})
	}
}

func TestASessionListsTheToolsOfItsKind(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ln := must(net.Listen("tcp", "127.0.0.1:0"))(t)
	a := stopApp(t, t.TempDir(), fakeruntime.Echo)
	defer a.Close()
	served := make(chan error, 1)
	go func() { served <- a.Serve(ctx, ln) }()
	bot := must(a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}}))(t)
	for _, tool := range []string{"shared_files_path", "apple_data_status"} {
		if err := a.Store.CreateRule(ctx, domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Server: "acorn", Tool: tool}, Action: domain.ActionDeny, Description: "an old rule", CreatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	refused := []string{"routine_create", "routine_suggest", "ask_user", "task_start"}
	for name, c := range map[string]struct {
		session domain.Session
		hidden  []string
	}{
		"chat":           {domain.ChatSession(bot.ID), nil},
		"group":          {domain.GroupSession(bot.ID, "g1"), nil},
		"routine beside": {domain.RoutineSession(bot.ID, "r1"), []string{"routine_create", "routine_suggest", "ask_user"}},
		"task":           {domain.TaskSession(bot.ID, "t1"), []string{"task_start"}},
	} {
		cs := must(openTools(ln.Addr().String(), bot.ID, must(a.Tokens.For(ctx, c.session))(t)))(t)
		defer cs.Close()
		var listed []string
		for _, tool := range must(cs.ListTools(ctx, nil))(t).Tools {
			listed = append(listed, tool.Name)
		}
		for _, tool := range refused {
			if slices.Contains(listed, tool) == slices.Contains(c.hidden, tool) {
				t.Errorf("%s: %s listed: %v", name, tool, slices.Contains(listed, tool))
			}
		}
		for tool, says := range map[string]string{"shared_files_path": "is gone. The folder that all bots share is " + a.Files.SharedDir(), "apple_data_status": "is gone."} {
			res := must(cs.CallTool(ctx, &mcp.CallToolParams{Name: tool}))(t)
			if text := res.Content[0].(*mcp.TextContent).Text; slices.Contains(listed, tool) || res.IsError || !strings.Contains(text, says) {
				t.Errorf("%s: %s answers %q", name, tool, text)
			}
		}
		if res := must(cs.CallTool(ctx, &mcp.CallToolParams{Name: "memory", Arguments: map[string]any{"command": "view", "path": "/memories"}}))(t); res.IsError {
			t.Errorf("%s: a rule for a tool that is gone stops memory: %v", name, res.Content[0])
		}
		if name == "task" {
			res := must(cs.CallTool(ctx, &mcp.CallToolParams{Name: "task_start", Arguments: map[string]any{"tasks": []any{map[string]any{"title": "x", "prompt": "y"}}}}))(t)
			if !res.IsError {
				t.Errorf("a task starts a task: %v", res.Content[0])
			}
		}
	}
	stop()
	<-served
}
