package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/pages"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// refused reports whether an error blames the input.
func refused(err error) bool {
	_, ok := errors.AsType[*pages.InvalidError](err)
	return ok
}

func TestNames(t *testing.T) {
	t.Parallel()
	for _, n := range []string{"a", "open-deals", "q3-plan-2026"} {
		if !pages.ValidName(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range []string{"", "Open", "a--b", "-a", "a-", "a b", "../x", "a/b", strings.Repeat("a", 65)} {
		if pages.ValidName(n) {
			t.Errorf("%q accepted", n)
		}
	}
	if got := pages.NameFrom("  Open deals — Q3 (2026)! "); got != "open-deals-q3-2026" {
		t.Errorf("NameFrom %q", got)
	}
}

func TestExcerpt(t *testing.T) {
	t.Parallel()
	md := "# Open deals\n\nUpdated **daily** by [the bot](http://x).\n\n| Name | Value |\n|---|---|\n| ACME | 10 |\n\n```\ncode\n```\nmore"
	if got := pages.Excerpt("", "markdown", md); got != "Open deals\nUpdated daily by the bot.\nName · Value" {
		t.Errorf("markdown excerpt %q", got)
	}
	// The title is not repeated.
	if got := pages.Excerpt("Open Deals", "markdown", md); got != "Updated daily by the bot.\nName · Value\nACME · 10" {
		t.Errorf("excerpt under title %q", got)
	}
	if got := pages.Excerpt("", "markdown", "````\n```\ncode\n```\ncode\n````\n```one line```\nmore"); got != "one line\nmore" {
		t.Errorf("excerpt around code %q", got)
	}
	h := `<html><head><title>T</title><style>p{color:red}</style></head><body><h1>Deals &amp; more</h1><script>var x=1</script><p>First <b>line</b></p><!-- c --><div>Second</div></body></html>`
	if got := pages.Excerpt("Report", "html", h); got != "Deals & more\nFirst line\nSecond" {
		t.Errorf("html excerpt %q", got)
	}
	long := strings.Repeat("word ", 200)
	if got := pages.Excerpt("", "markdown", long); len([]rune(got)) > 281 || !strings.HasSuffix(got, "…") {
		t.Errorf("long excerpt %d", len(got))
	}
}

func TestMarkdownSection(t *testing.T) {
	t.Parallel()
	md := "# Plan\n\nIntro\n\n## Status\n\nold status\n\n### Detail\n\nold detail\n\n## Next\n\nnext steps\n"
	got, err := pages.ReplaceMarkdownSection(md, "status", "All green.")
	if err != nil {
		t.Fatal(err)
	}
	want := "# Plan\n\nIntro\n\n## Status\n\nAll green.\n\n## Next\n\nnext steps\n"
	if got != want {
		t.Errorf("got %q", got)
	}
	// The last section runs to the end; a body that repeats the heading keeps one heading.
	got, _ = pages.ReplaceMarkdownSection(md, "## Next", "## Next\n\nShip it.")
	if !strings.HasSuffix(got, "## Next\n\nShip it.") || strings.Count(got, "## Next") != 1 {
		t.Errorf("last section %q", got)
	}
	// A heading inside a code block is not a heading.
	code := "# A\n\n```\n# B\n```\n\n# B\n\nreal\n"
	got, _ = pages.ReplaceMarkdownSection(code, "B", "new")
	if !strings.Contains(got, "```\n# B\n```") || !strings.HasSuffix(got, "# B\n\nnew") {
		t.Errorf("code fence %q", got)
	}
	// A block with four marks shows one with three; ~~~ does not end ```; code in one line opens nothing.
	for _, block := range []string{"````\n```\n# B\n```\n# B\n````", "```\n~~~\n# B\n```", "```code```"} {
		got, err := pages.ReplaceMarkdownSection("# A\n\n"+block+"\n\n# B\n\nreal\n", "B", "new")
		if want := "# A\n\n" + block + "\n\n# B\n\nnew"; err != nil || got != want {
			t.Errorf("%q: %q %v", block, got, err)
		}
	}
	if _, err := pages.ReplaceMarkdownSection(md, "Missing", "x"); !refused(err) {
		t.Errorf("missing heading: %v", err)
	}
}

// The approval card shows Apply's result before Update runs.
func TestApplyRefusesAnIncompleteChange(t *testing.T) {
	t.Parallel()
	p := domain.Page{Format: domain.PageMarkdown, Title: "Plan", Content: domain.Ptr("# Status\n\nold")}
	for _, in := range []pages.UpdateInput{{Section: "Status"}, {}, {Edits: make([]pages.Edit, pages.MaxEdits+1)}} {
		if _, err := pages.Apply(p, in); !refused(err) {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

func TestHTMLSection(t *testing.T) {
	t.Parallel()
	h := `<body><div id="kpis"><div class="k">1</div><div class="k">2</div></div><p id='note'>old</p><div id="kpis2">x</div></body>`
	got, err := pages.ReplaceHTMLSection(h, "kpis", `<div class="k">9</div>`)
	if err != nil {
		t.Fatal(err)
	}
	if got != `<body><div id="kpis"><div class="k">9</div></div><p id='note'>old</p><div id="kpis2">x</div></body>` {
		t.Errorf("got %s", got)
	}
	got, _ = pages.ReplaceHTMLSection(h, "#note", "new")
	if !strings.Contains(got, `<p id='note'>new</p>`) {
		t.Errorf("got %s", got)
	}
	if _, err := pages.ReplaceHTMLSection(h, "nope", "x"); !refused(err) {
		t.Errorf("missing id: %v", err)
	}
	if _, err := pages.ReplaceHTMLSection(`<div id="a">open`, "a", "x"); !refused(err) {
		t.Errorf("unclosed: %v", err)
	}
}

func setup(t *testing.T) (*app.App, context.Context, domain.Bot) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	a, err := app.New(ctx, app.Options{DataDir: storetest.Dir(t), Sealer: store.NewDevSealer(),
		Factories: []runtime.Factory{&fakeruntime.Factory{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); a.Engine.Stop(); a.Close() })
	name := "Pager"
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}})
	if err != nil {
		t.Fatal(err)
	}
	return a, ctx, b
}

func cards(t *testing.T, a *app.App, ctx context.Context, b domain.Bot) []domain.PageCardData {
	t.Helper()
	items, err := a.Store.ItemsByKind(ctx, b.ThreadID, []domain.ItemKind{domain.KindPage}, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.PageCardData
	for _, it := range items {
		var d domain.PageCardData
		json.Unmarshal(it.Data, &d)
		out = append(out, d)
	}
	return out
}

func TestWriteUpdateHistoryRestore(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	sub, _, _, _ := a.Bus.Subscribe(0, 100)
	defer sub.Close()
	svc := a.Pages

	p, created, err := svc.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Open deals", Format: "markdown",
		Content: "# Deals\n\n## Status\n\nnone yet\n", TurnID: "T1"})
	if err != nil || !created || p.Version != 1 {
		t.Fatalf("write %+v %v %v", p, created, err)
	}
	// Same turn, second change: one card, still "created".
	if _, err := svc.Update(ctx, pages.UpdateInput{BotID: b.ID, Name: "deals", Section: "Status", SectionContent: domain.Ptr("3 open"), TurnID: "T1"}); err != nil {
		t.Fatal(err)
	}
	cs := cards(t, a, ctx, b)
	if len(cs) != 1 || cs[0].Action != "created" || cs[0].Version != 2 || cs[0].Title != "Open deals" {
		t.Fatalf("cards after one turn %+v", cs)
	}
	// Another turn: a second card.
	p, err = svc.Update(ctx, pages.UpdateInput{BotID: b.ID, Name: "deals", Edits: []pages.Edit{{Find: "3 open", Replace: "4 open"}}, Title: "Deals", TurnID: "T2"})
	if err != nil || p.Version != 3 || p.Title != "Deals" || !strings.Contains(*p.Content, "4 open") {
		t.Fatalf("update %+v %v", p, err)
	}
	cs = cards(t, a, ctx, b)
	if len(cs) != 2 || cs[1].Action != "updated" || cs[1].Version != 3 {
		t.Fatalf("cards after two turns %+v", cs)
	}
	// Edits are all or nothing.
	_, err = svc.Update(ctx, pages.UpdateInput{BotID: b.ID, Name: "deals", Edits: []pages.Edit{{Find: "4 open", Replace: "5 open"}, {Find: "missing", Replace: "x"}}})
	if !refused(err) {
		t.Fatalf("bad edit: %v", err)
	}
	_, err = svc.Update(ctx, pages.UpdateInput{BotID: b.ID, Name: "deals", Edits: []pages.Edit{{Find: "#", Replace: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "occurs") {
		t.Fatalf("ambiguous edit: %v", err)
	}
	cur, _ := a.Store.PageByName(ctx, b.ID, "deals")
	if cur.Version != 3 || !strings.Contains(*cur.Content, "4 open") {
		t.Fatalf("a failed update changed the page: %+v", cur)
	}
	// Bad input.
	for _, in := range []pages.WriteInput{
		{BotID: b.ID, Name: "Bad Name", Title: "x", Content: "x"},
		{BotID: b.ID, Name: "x", Title: " ", Content: "x"},
		{BotID: b.ID, Name: "x", Title: "x", Format: "pdf", Content: "x"},
		{BotID: b.ID, Name: "x", Title: "x", Content: strings.Repeat("x", pages.MaxContent+1)},
	} {
		if _, _, err := svc.Write(ctx, in); !refused(err) {
			t.Errorf("%+v: %v", in.Name, err)
		}
	}

	// History keeps the last 20; restore makes a new version.
	for i := 0; i < 25; i++ {
		if _, _, err := svc.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Deals", Content: strings.Repeat("v", i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	vs, _ := a.Store.PageVersions(ctx, p.ID)
	if len(vs) != store.PageVersionsKept || vs[0].Version != 28 || vs[len(vs)-1].Version != 9 || vs[0].Content != nil {
		t.Fatalf("versions %d first %d last %d", len(vs), vs[0].Version, vs[len(vs)-1].Version)
	}
	r, err := svc.Restore(ctx, p.ID, 10)
	if err != nil || r.Version != 29 || *r.Content != strings.Repeat("v", 7) || r.UpdatedBy != "user" {
		t.Fatalf("restore %+v %v", r, err)
	}
	v, _ := a.Store.PageVersion(ctx, p.ID, 29)
	if v.Source != "restore" || v.RestoredFrom == nil || *v.RestoredFrom != 10 {
		t.Fatalf("restored version %+v", v)
	}
	if _, err := svc.Restore(ctx, p.ID, 2); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("restore of a dropped version: %v", err)
	}
	if n := len(cards(t, a, ctx, b)); n != 2 {
		t.Fatalf("writes without a turn or restores made cards: %d", n)
	}

	if err := svc.Delete(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.Page(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("page still there")
	}
	if vs, _ := a.Store.PageVersions(ctx, p.ID); len(vs) != 0 {
		t.Fatal("versions still there")
	}

	// Events: page.updated without content, page.deleted.
	seen := map[string]int{}
	timeout := time.After(2 * time.Second)
	for seen[events.TypePageDeleted] == 0 {
		select {
		case ev := <-sub.C:
			seen[ev.Type]++
			if ev.Type == events.TypePageUpdated && strings.Contains(string(ev.Data), `"content"`) {
				t.Fatalf("page.updated carries content: %s", ev.Data)
			}
		case <-timeout:
			t.Fatalf("events %v", seen)
		}
	}
	if seen[events.TypePageUpdated] != 29 { // 3 changes, 25 writes, 1 restore; failed updates publish nothing
		t.Fatalf("page.updated %d", seen[events.TypePageUpdated])
	}
}

func TestPagesBelongToTheirBot(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	name := "Other"
	o, _ := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}})
	if _, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "plan", Title: "Plan", Content: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Pages.Update(ctx, pages.UpdateInput{BotID: o.ID, Name: "plan", Title: "Hijack"}); !refused(err) {
		t.Fatalf("another bot changed the page: %v", err)
	}
	p, created, err := a.Pages.Write(ctx, pages.WriteInput{BotID: o.ID, Name: "plan", Title: "Its own plan", Content: "y"})
	if err != nil || !created {
		t.Fatalf("same name for another bot: %v", err)
	}
	all, _ := a.Store.Pages(ctx, store.PageFilter{})
	mine, _ := a.Store.Pages(ctx, store.PageFilter{BotID: o.ID})
	found, _ := a.Store.Pages(ctx, store.PageFilter{Query: "OWN"})
	if len(all) != 2 || all[0].ID != p.ID || len(mine) != 1 || len(found) != 1 || found[0].ID != p.ID {
		t.Fatalf("lists %d %d %d", len(all), len(mine), len(found))
	}
	if err := a.Bots.Delete(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := a.Store.Pages(ctx, store.PageFilter{}); len(all) != 1 {
		t.Fatalf("a deleted bot's page is listed")
	}
}
