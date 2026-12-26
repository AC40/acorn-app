package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func addItem(t *testing.T, s *Store, b domain.Bot, kind domain.ItemKind, status domain.ItemStatus, text string, data any, at time.Time) domain.Item {
	t.Helper()
	it := domain.Item{ThreadID: b.ThreadID, Kind: kind, Status: status, Text: &text,
		Author: domain.Author{Type: domain.AuthorUser}, CreatedAt: at}
	if kind != domain.KindUserMessage {
		it.Author = domain.Author{Type: domain.AuthorBot, ID: &b.ID, Name: &b.Name}
	}
	if data != nil {
		it.Data = domain.MustJSON(data)
	}
	if err := s.CreateItem(context.Background(), &it); err != nil {
		t.Fatal(err)
	}
	return it
}

func hitSeqs(hs []domain.SearchHit) []int64 {
	out := make([]int64, len(hs))
	for i, h := range hs {
		out[i] = h.Seq
	}
	return out
}

func search(t *testing.T, s *Store, q string, f SearchFilter) []domain.SearchHit {
	t.Helper()
	hs, _, err := s.SearchItems(context.Background(), q, f)
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	return hs
}

// A database made before message search gets its items indexed by the
// migration.
func TestSearchBackfill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "acorn.db")
	ctx := context.Background()
	s := openAt(t, path, "CREATE VIRTUAL TABLE items_fts")
	for _, q := range []string{
		`INSERT INTO bots (id, handle, name, avatar, brain, permissions, approval_preset, thread_id, created_at, updated_at, last_activity_at)
			VALUES ('b1', 'old', 'Old', '{}', '{}', '{}', 'balanced', 't1', 0, 0, 0)`,
		`INSERT INTO threads (id, bot_id, last_seq, created_at) VALUES ('t1', 'b1', 4, 0)`,
		`INSERT INTO items (id, thread_id, seq, kind, author, status, text, data, created_at, updated_at) VALUES
			('i1', 't1', 1, 'user_message', '{"type":"user"}', 'done', 'Please renew the passport', '{}', 1, 1),
			('i2', 't1', 2, 'thinking', '{"type":"bot"}', 'done', 'passport thoughts', '{}', 2, 2),
			('i3', 't1', 3, 'tool_call', '{"type":"bot"}', 'done', NULL, '{"title":"Search passport office hours","output":"secret passport output"}', 3, 3),
			('i4', 't1', 4, 'assistant_message', '{"type":"bot"}', 'streaming', 'passport half', '{}', 4, 4)`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()

	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hs := search(t, s, "passport", SearchFilter{})
	if got := hitSeqs(hs); len(got) != 2 {
		// the message and the tool title; not thinking, not tool output,
		// not text that is still streaming
		t.Fatalf("backfill hits %v", got)
	}
	if hs := search(t, s, "output", SearchFilter{}); len(hs) != 0 {
		t.Fatalf("tool output is indexed: %v", hitSeqs(hs))
	}
}

// The triggers index what the queries ask for.
func TestTriggersIndexTheSearchKinds(t *testing.T) {
	s := openTest(t)
	in := `kind IN ('` + strings.Join(searchKinds, "', '") + `')`
	triggers, err := list(context.Background(), s.db, scanText, `SELECT sql FROM sqlite_master WHERE name IN ('items_fts_ai', 'items_fts_au')`)
	if err != nil || len(triggers) != 2 {
		t.Fatalf("%d triggers: %v", len(triggers), err)
	}
	for _, sql := range triggers {
		if !strings.Contains(sql, in) {
			t.Errorf("%s\nhas no %s", sql, in)
		}
	}
}

func TestSearchLiveUpdates(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	b := newBot(t, s, "ada")
	now := time.Now()
	u := addItem(t, s, b, domain.KindUserMessage, domain.ItemQueued, "book the dentist appointment", nil, now)
	if hs := search(t, s, "dentist", SearchFilter{}); len(hs) != 1 || hs[0].ItemID != u.ID || hs[0].BotID != b.ID {
		t.Fatalf("new item: %+v", hs)
	}
	// Streaming text is indexed when it is complete.
	a := addItem(t, s, b, domain.KindAssistantMessage, domain.ItemStreaming, "I booked", nil, now)
	a.Text = domain.Ptr("I booked the orthodontist for Friday")
	if err := s.SaveItem(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if hs := search(t, s, "orthodontist", SearchFilter{}); len(hs) != 0 {
		t.Fatal("streaming text was indexed")
	}
	a.Status = domain.ItemDone
	if err := s.SaveItem(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if hs := search(t, s, "orthodontist", SearchFilter{}); len(hs) != 1 {
		t.Fatal("finished text not indexed")
	}
	// An edit replaces the old words.
	a.Text = domain.Ptr("I booked the hygienist")
	_ = s.SaveItem(ctx, &a)
	if hs := search(t, s, "orthodontist", SearchFilter{}); len(hs) != 0 {
		t.Fatal("old text still found")
	}
	if hs := search(t, s, "hygienist", SearchFilter{}); len(hs) != 1 {
		t.Fatal("new text not found")
	}
	// Tool calls: the title, updated with the call.
	tc := addItem(t, s, b, domain.KindToolCall, domain.ItemDone, "", map[string]any{"title": "Read calendar"}, now)
	if hs := search(t, s, "calendar", SearchFilter{}); len(hs) != 1 || hs[0].Kind != domain.KindToolCall {
		t.Fatal("tool title not found")
	}
	tc.Data = domain.MustJSON(map[string]any{"title": "Read agenda", "output": "calendar"})
	_ = s.SaveItem(ctx, &tc)
	if hs := search(t, s, "calendar", SearchFilter{}); len(hs) != 0 {
		t.Fatal("tool output or old title found")
	}
	// Deleted items and deleted bots are gone from the results.
	if _, err := s.DB().ExecContext(ctx, `DELETE FROM items WHERE id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if hs := search(t, s, "dentist", SearchFilter{}); len(hs) != 0 {
		t.Fatal("deleted item found")
	}
	_ = s.DeleteBot(ctx, b.ID, domain.Now(), domain.BotTrash{})
	if hs := search(t, s, "hygienist", SearchFilter{}); len(hs) != 0 {
		t.Fatal("item of a deleted bot found")
	}
	// Invalid JSON in data does not break writing.
	bad := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindToolCall, Status: domain.ItemDone, Data: json.RawMessage(`{bad`)}
	if err := s.CreateItem(ctx, &bad); err != nil {
		t.Fatalf("bad json: %v", err)
	}
}

func TestMessageQuery(t *testing.T) {
	cases := map[string]string{
		"":                       "",
		"   ":                    "",
		"deploy":                 `"deploy"*`,
		"Deploy server":          `"deploy"* AND "server"*`,
		`"exact phrase" more`:    `"exact phrase" AND "more"*`,
		`"unclosed phrase`:       `"unclosed phrase"`,
		"e-mail":                 `"e mail"*`,
		"a b":                    "",
		"cats -dogs":             `"cats"* NOT "dogs"`,
		"-dogs":                  "",
		`NEAR( OR AND *"`:        `"near"* AND "or"* AND "and"*`,
		"Größe":                  `"größe"*`,
		"東":                      `"東"*`,
		"x - y":                  "",
		"fix bug #42":            `"fix"* AND "bug"* AND "42"*`,
		`price "$5"`:             `"price"* AND "5"`,
		`he said "it's fine" ok`: `"he"* AND "said"* AND "it s fine" AND "ok"*`,
	}
	for in, want := range cases {
		if got := MessageQuery(in); got != want {
			t.Errorf("MessageQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSearchSyntaxAndSnippets(t *testing.T) {
	s := openTest(t)
	b := newBot(t, s, "ada")
	now := time.Now()
	addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "The deployment of the new server failed", nil, now)
	addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "Server is new and deployed again", nil, now)
	addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "Café crème 😀 bill for the new server", nil, now)

	if got := hitSeqs(search(t, s, "deplo", SearchFilter{Newest: true})); len(got) != 2 {
		t.Fatalf("prefix: %v", got)
	}
	if got := hitSeqs(search(t, s, `"new server"`, SearchFilter{Newest: true})); len(got) != 2 || got[0] != 3 || got[1] != 1 {
		t.Fatalf("phrase: %v", got)
	}
	if got := hitSeqs(search(t, s, "server -failed", SearchFilter{Newest: true})); len(got) != 2 || got[0] != 3 {
		t.Fatalf("not: %v", got)
	}
	if got := hitSeqs(search(t, s, "cafe", SearchFilter{})); len(got) != 1 {
		t.Fatalf("diacritics: %v", got)
	}
	// Snippet ranges are UTF-16 offsets of the marked words.
	hs := search(t, s, "bill", SearchFilter{})
	if len(hs) != 1 || len(hs[0].Ranges) != 1 {
		t.Fatalf("snippet: %+v", hs)
	}
	h := hs[0]
	if h.Snippet != "Café crème 😀 bill for the new server" || h.Ranges[0] != (domain.TextRange{Start: 14, Length: 4}) {
		t.Fatalf("snippet %q ranges %+v", h.Snippet, h.Ranges)
	}
}

func TestSearchRankingAndFilters(t *testing.T) {
	s := openTest(t)
	b := newBot(t, s, "ada")
	c := newBot(t, s, "bob")
	now := time.Now()
	old := now.Add(-400 * 24 * time.Hour)
	// Filler so that "invoice" is rare enough for bm25 to mean something.
	for range 30 {
		addItem(t, s, c, domain.KindUserMessage, domain.ItemDone, "nothing to see here today", nil, old)
	}
	o := addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "invoice from the printer shop", nil, old)
	n := addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "invoice from the bakery", nil, now)
	tc := addItem(t, s, b, domain.KindToolCall, domain.ItemDone, "", map[string]any{"title": "invoice from the bakery"}, now)
	dense := addItem(t, s, c, domain.KindAssistantMessage, domain.ItemDone, "invoice invoice invoice", nil, old)

	hs := search(t, s, "invoice", SearchFilter{})
	if len(hs) != 4 {
		t.Fatalf("hits %v", hitSeqs(hs))
	}
	pos := map[string]int{}
	for i, h := range hs {
		pos[h.ItemID] = i
	}
	// The same words: newer first, and a message before a tool title.
	if pos[n.ID] > pos[o.ID] || pos[n.ID] > pos[tc.ID] {
		t.Fatalf("order %v", hs)
	}
	// A much better match still wins over recency.
	if pos[dense.ID] > pos[o.ID] {
		t.Fatalf("dense match ranked below a weak old one: %v", hs)
	}

	if hs := search(t, s, "invoice", SearchFilter{BotID: c.ID}); len(hs) != 1 || hs[0].ItemID != dense.ID {
		t.Fatalf("botId filter %+v", hs)
	}
	if hs := search(t, s, "invoice", SearchFilter{Kinds: []domain.ItemKind{domain.KindToolCall}}); len(hs) != 1 || hs[0].ItemID != tc.ID {
		t.Fatalf("kind filter %+v", hs)
	}
	if hs := search(t, s, "invoice", SearchFilter{BotID: b.ID, BeforeSeq: n.Seq}); len(hs) != 1 || hs[0].ItemID != o.ID {
		t.Fatalf("before filter %+v", hs)
	}
	hs, more, _ := s.SearchItems(context.Background(), "invoice", SearchFilter{Limit: 2, Newest: true})
	if len(hs) != 2 || !more || hs[0].ItemID != tc.ID {
		t.Fatalf("limit/newest %v %v", hitSeqs(hs), more)
	}
}

func TestReactions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	b := newBot(t, s, "ada")
	it := addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "done", nil, time.Now())
	user := domain.Author{Type: domain.AuthorUser}
	bot := domain.Author{Type: domain.AuthorBot, ID: &b.ID}
	t0 := domain.Now()

	got, changed, err := s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "👍", Author: user, Add: true, At: t0})
	if err != nil || !changed || len(got.Reactions) != 1 {
		t.Fatalf("add: %v %v %+v", changed, err, got.Reactions)
	}
	if _, changed, _ = s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "👍", Author: user, Add: true}); changed {
		t.Fatal("adding twice changed something")
	}
	s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "❤️", Author: user, Add: true, At: t0.Add(time.Second)})
	s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "👀", Author: bot, Add: true, Replace: true})
	got, _, _ = s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "✅", Author: bot, Add: true, Replace: true})
	if len(got.Reactions) != 3 || got.Reactions[2].Emoji != "✅" {
		t.Fatalf("bot replace: %+v", got.Reactions)
	}
	// Reactions survive an update of the item by the engine and come back
	// with it.
	it.Text = domain.Ptr("done, really")
	if err := s.SaveItem(ctx, &it); err != nil || len(it.Reactions) != 3 {
		t.Fatalf("save: %v %+v", err, it.Reactions)
	}
	listed, _, _ := s.ListItems(ctx, b.ThreadID, 0, 0, 10)
	if len(listed[0].Reactions) != 3 {
		t.Fatalf("list: %+v", listed[0].Reactions)
	}
	// Reacted-since sees user reactions only.
	since, _ := s.ItemsReactedSince(ctx, b.ThreadID, t0.Add(500*time.Millisecond), 10)
	if len(since) != 1 {
		t.Fatalf("since: %d", len(since))
	}
	since, _ = s.ItemsReactedSince(ctx, b.ThreadID, t0.Add(2*time.Second), 10)
	if len(since) != 0 {
		t.Fatalf("since later: %d", len(since))
	}
	// Remove.
	got, changed, _ = s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "👍", Author: user})
	if !changed || len(got.Reactions) != 2 {
		t.Fatalf("remove: %+v", got.Reactions)
	}
	s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "❤️", Author: user})
	got, _, _ = s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: "✅", Author: bot})
	if got.Reactions != nil {
		t.Fatalf("all removed: %+v", got.Reactions)
	}
	if since, _ := s.ItemsReactedSince(ctx, b.ThreadID, time.Time{}, 10); len(since) != 0 {
		t.Fatal("reacted_at not cleared")
	}
	// A limit per author.
	for i, e := range []string{"1️⃣", "2️⃣", "3️⃣", "4️⃣", "5️⃣", "6️⃣", "7️⃣", "8️⃣", "9️⃣"} {
		_, _, err := s.ChangeReaction(ctx, ReactionChange{ItemID: it.ID, Emoji: e, Author: user, Add: true})
		if (i < MaxReactionsPerAuthor) != (err == nil) || (err != nil && !errors.Is(err, ErrTooManyReactions)) {
			t.Fatalf("reaction %d: %v", i, err)
		}
	}
	if _, _, err := s.ChangeReaction(ctx, ReactionChange{ItemID: "nope", Emoji: "👍", Author: user, Add: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item: %v", err)
	}
}
