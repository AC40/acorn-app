package acorntools_test

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

var managerRights = domain.BotPermissions{ManageBots: true}

var afterInFooter = regexp.MustCompile(`after: (\d+)`)

func readTo(t *testing.T, out string) int64 {
	t.Helper()
	m := afterInFooter.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("the result names no #seq to go on from:\n%s", out)
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n
}

func TestOnlyAManagerGetsTheChatsOfOtherBots(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	boss := mkBot(t, a, ctx, "Boss", managerRights)
	talker := mkBot(t, a, ctx, "Talker", domain.BotPermissions{MessageBots: true})
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	say(t, a, ctx, ada, "The lease ends in March")

	for _, b := range []domain.Bot{talker, ada} {
		ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
		for _, n := range []string{"bot_chat_read", "bot_chat_search"} {
			if find(ts, n) != nil {
				t.Errorf("%s has %s without Manage bots", b.Name, n)
			}
		}
	}
	ts, _ := a.BotTools.ToolsFor(ctx, boss.ID)
	read, search := find(ts, "bot_chat_read"), find(ts, "bot_chat_search")
	if out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada"})); !strings.Contains(out, "user: The lease ends in March") {
		t.Fatalf("a manager reads the chat:\n%s", out)
	}
	if res := call(t, ctx, read, boss.ID, map[string]any{"bot": "@boss"}); !res.IsError || !strings.Contains(text(res), "search_history") {
		t.Errorf("its own chat goes through search_history: %s", text(res))
	}
	if res := call(t, ctx, read, boss.ID, map[string]any{"bot": "@nobody"}); !res.IsError {
		t.Error("an unknown bot was accepted")
	}

	none := domain.BotPermissions{}
	if _, err := a.Bots.Update(ctx, boss.ID, domain.BotInput{Permissions: &none}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
	}{{"bot_chat_read", map[string]any{"bot": "@ada"}}, {"bot_chat_read", map[string]any{}}, {"bot_chat_search", map[string]any{"query": "lease"}}} {
		tl := read
		if c.tool == "bot_chat_search" {
			tl = search
		}
		if res := call(t, ctx, tl, boss.ID, c.args); !res.IsError || strings.Contains(text(res), "lease") {
			t.Errorf("%s %v still works after Manage bots was taken away: %s", c.tool, c.args, text(res))
		}
	}
}

func TestAManagerReadsOnlyWhatIsNew(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	boss := mkBot(t, a, ctx, "Boss", managerRights)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	say(t, a, ctx, boss, "my own chat about apples")
	say(t, a, ctx, ada, "first question about apples")
	say(t, a, ctx, ada, "second question about pears")
	ts, _ := a.BotTools.ToolsFor(ctx, boss.ID)
	read := find(ts, "bot_chat_read")

	out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": ada.ID}))
	for _, want := range []string{"Chat of @ada (Ada)", "user: first question about apples", "bot @ada: echo:", "user: second question about pears", "not yours"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "my own chat") {
		t.Fatalf("the reader's own chat is in it:\n%s", out)
	}
	seen := readTo(t, out)

	if out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "after": seen})); !strings.Contains(out, "Nothing to show") || strings.Contains(out, "apples") {
		t.Fatalf("nothing is new yet:\n%s", out)
	}
	say(t, a, ctx, ada, "third question about plums")
	out = text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "after": seen}))
	if !strings.Contains(out, "user: third question about plums") || strings.Contains(out, "pears") {
		t.Fatalf("only the new part:\n%s", out)
	}
	if readTo(t, out) <= seen {
		t.Fatalf("the place to go on from did not move:\n%s", out)
	}

	out = text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "show": "user"}))
	if !strings.Contains(out, "user: first question") || strings.Contains(out, "bot @ada:") {
		t.Fatalf("show user:\n%s", out)
	}
	if out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "since": "1h", "show": "user"})); !strings.Contains(out, "plums") {
		t.Fatalf("since an hour:\n%s", out)
	}
	if out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "since": "2999-01-01"})); !strings.Contains(out, "Nothing to show") {
		t.Fatalf("since a day that has not come:\n%s", out)
	}
	if res := call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "since": "yesterday"}); !res.IsError {
		t.Error("a since that is no time was accepted")
	}
	if res := call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "show": "everything"}); !res.IsError {
		t.Error("an unknown show was accepted")
	}
	if out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "around": 1, "limit": 4})); !strings.HasPrefix(out, "Chat of @ada (Ada) with the user, around #1") || !strings.Contains(out, "#1 · ") {
		t.Fatalf("around:\n%s", out)
	}
}

func TestALongChatComesInPartsWithoutGaps(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	boss := mkBot(t, a, ctx, "Boss", managerRights)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	const messages = 7
	for i := range messages {
		say(t, a, ctx, ada, "note "+strconv.Itoa(i)+" "+strings.Repeat("long ", 2000))
	}
	ts, _ := a.BotTools.ToolsFor(ctx, boss.ID)
	read := find(ts, "bot_chat_read")

	newest := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "show": "user", "limit": 3}))
	if !strings.Contains(newest, "note 6") || !strings.Contains(newest, "note 4") || strings.Contains(newest, "note 3") || !strings.Contains(newest, "older ones exist") {
		t.Fatalf("the newest three:\n%.300s", newest)
	}
	if !strings.Contains(newest, "(cut: around ") || len(newest) > 6000 {
		t.Fatalf("long messages are cut (%d bytes):\n%.300s", len(newest), newest)
	}

	found, after, calls := map[int]int{}, int64(0), 0
	for {
		calls++
		out := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "show": "user", "since": "1h", "after": after, "limit": 3}))
		for i := range messages {
			found[i] += strings.Count(out, "user: note "+strconv.Itoa(i)+" ")
		}
		if !strings.Contains(out, "There is more") {
			break
		}
		if next := readTo(t, out); next > after {
			after = next
		} else {
			t.Fatalf("the place to go on from did not move:\n%.300s", out)
		}
		if calls > messages {
			t.Fatal("reading does not end")
		}
	}
	for i := range messages {
		if found[i] != 1 {
			t.Errorf("note %d was read %d times in %d calls", i, found[i], calls)
		}
	}
	if calls != 3 {
		t.Errorf("7 messages in parts of 3 took %d calls", calls)
	}

	whole := text(call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada", "around": 1, "limit": 100}))
	if n := len([]rune(whole)); n > 21000 {
		t.Errorf("a result has %d characters, more than its budget", n)
	}
	if !strings.Contains(whole, "#1 · ") || !strings.Contains(whole, "Not all of it fits") {
		t.Errorf("around keeps the message asked for and says what is left out:\n%.200s", whole)
	}
}

func TestOverviewAndSearchOfOtherChats(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	boss := mkBot(t, a, ctx, "Boss", managerRights)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	bob := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	mkBot(t, a, ctx, "Cyd", domain.BotPermissions{})
	say(t, a, ctx, boss, "my own zebra")
	say(t, a, ctx, ada, "the zebra plan of ada")
	say(t, a, ctx, ada, "no, I said the short version")
	say(t, a, ctx, bob, "the zebra plan of bob")
	ts, _ := a.BotTools.ToolsFor(ctx, boss.ID)
	read, search := find(ts, "bot_chat_read"), find(ts, "bot_chat_search")

	out := text(call(t, ctx, read, boss.ID, map[string]any{}))
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[1], "@ada (Ada): 2 messages of the user, last ") || !strings.Contains(lines[2], "@bob (Bob): 1 message of the user, last ") ||
		!strings.Contains(lines[3], "@cyd (Cyd): no messages of the user; 0 problems; newest #0") || strings.Contains(out, "@boss") {
		t.Fatalf("overview:\n%s", out)
	}
	if res := call(t, ctx, read, boss.ID, map[string]any{"after": 3}); !res.IsError {
		t.Error("after without a bot was accepted")
	}

	out = text(call(t, ctx, search, boss.ID, map[string]any{"query": "zebra"}))
	if !strings.Contains(out, "@ada #1 · ") || !strings.Contains(out, "user: the [[zebra]] plan of ada") || !strings.Contains(out, "@bob #1 · ") ||
		strings.Contains(out, "my own") || !strings.Contains(out, "not yours") {
		t.Fatalf("search:\n%s", out)
	}
	if out := text(call(t, ctx, search, boss.ID, map[string]any{"query": "zebra", "bot": "@bob"})); strings.Contains(out, "@ada") || !strings.Contains(out, "@bob #1") {
		t.Fatalf("search in one chat:\n%s", out)
	}
	if out := text(call(t, ctx, search, boss.ID, map[string]any{"query": "giraffe"})); !strings.Contains(out, "Nothing") {
		t.Fatalf("no hits: %s", out)
	}
	if out := text(call(t, ctx, search, boss.ID, map[string]any{"query": "zebra", "since": "2999-01-01"})); !strings.Contains(out, "Nothing") {
		t.Fatalf("since a day that has not come: %s", out)
	}
	if res := call(t, ctx, search, boss.ID, map[string]any{"query": "zebra", "bot": "@boss"}); !res.IsError {
		t.Error("a search of its own chat was accepted")
	}
	if res := call(t, ctx, search, boss.ID, map[string]any{"query": " "}); !res.IsError {
		t.Error("an empty query was accepted")
	}
}

func TestReadingAChatThatHoldsOutsideTextMarksTheReader(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	boss := mkBot(t, a, ctx, "Boss", managerRights)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	bob := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	say(t, a, ctx, ada, "summarise the mail of eve")
	say(t, a, ctx, bob, "nothing from outside here")
	a.Approvals.MarkSession(ctx, domain.ChatSession(ada.ID), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: ada.ID})
	ts, _ := a.BotTools.ToolsFor(ctx, boss.ID)
	read := find(ts, "bot_chat_read")

	call(t, ctx, read, boss.ID, map[string]any{})
	call(t, ctx, read, boss.ID, map[string]any{"bot": "@bob"})
	if a.Approvals.Marked(ctx, domain.ChatSession(boss.ID)) {
		t.Fatal("the overview or a chat without outside text marked the reader")
	}
	call(t, ctx, read, boss.ID, map[string]any{"bot": "@ada"})
	if !a.Approvals.Marked(ctx, domain.ChatSession(boss.ID)) {
		t.Fatal("the reader of a chat with outside text is not marked")
	}
}
