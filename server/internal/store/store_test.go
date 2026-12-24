package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "acorn.db"), NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newBot(t *testing.T, s *Store, handle string) domain.Bot {
	t.Helper()
	now := domain.Now()
	b := domain.Bot{ID: domain.NewID(), Handle: handle, Name: handle, ThreadID: domain.NewID(),
		Brain: domain.Brain{Kind: "acp", AgentID: "fake"}, ApprovalPreset: domain.PresetBalanced,
		CreatedAt: now, UpdatedAt: now}
	if err := s.CreateBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMigrateTwice(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	for range 2 {
		s, err := Open(ctx, filepath.Join(dir, "a.db"), nil)
		if err != nil {
			t.Fatal(err)
		}
		v, _ := s.SchemaVersion(ctx)
		if v != len(migrations) {
			t.Fatalf("version %d", v)
		}
		s.Close()
	}
}

func TestBotsAndItems(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	b := newBot(t, s, "ada")
	if err := s.CreateBot(ctx, domain.Bot{ID: domain.NewID(), Handle: "ada", ThreadID: domain.NewID()}); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	got, err := s.Bot(ctx, "ada")
	if err != nil || got.ID != b.ID {
		t.Fatalf("by handle: %v %v", got.ID, err)
	}
	if got.SecretIDs != nil || got.ConnectionIDs == nil {
		t.Fatalf("ids: %#v %#v", got.SecretIDs, got.ConnectionIDs)
	}

	// Seq is per thread and has no gaps under concurrency.
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			txt := "hello"
			kind := domain.KindAssistantMessage
			if i%2 == 0 {
				kind = domain.KindUserMessage
			}
			it := domain.Item{ThreadID: b.ThreadID, Kind: kind, Status: domain.ItemDone, Text: &txt,
				Author: domain.Author{Type: domain.AuthorUser}}
			if err := s.CreateItem(ctx, &it); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	items, more, err := s.ListItems(ctx, b.ThreadID, 0, 0, 50)
	if err != nil || more || len(items) != 20 {
		t.Fatalf("list: %d %v %v", len(items), more, err)
	}
	seqs := make([]int, len(items))
	for i, it := range items {
		seqs[i] = int(it.Seq)
	}
	if !sort.IntsAreSorted(seqs) || seqs[0] != 1 || seqs[19] != 20 {
		t.Fatalf("seqs %v", seqs)
	}
	page, more, _ := s.ListItems(ctx, b.ThreadID, 11, 0, 5)
	if !more || len(page) != 5 || page[0].Seq != 6 || page[4].Seq != 10 {
		t.Fatalf("before page: %v %d", more, len(page))
	}
	page, more, _ = s.ListItems(ctx, b.ThreadID, 0, 18, 5)
	if more || len(page) != 2 || page[0].Seq != 19 {
		t.Fatalf("after page: %v %d", more, len(page))
	}

	got, _ = s.Bot(ctx, b.ID)
	if got.UnreadCount != 10 || got.LastItemPreview == nil {
		t.Fatalf("unread %d preview %v", got.UnreadCount, got.LastItemPreview)
	}
	s.MarkRead(ctx, b.ThreadID, 20)
	got, _ = s.Bot(ctx, b.ID)
	if got.UnreadCount != 0 {
		t.Fatalf("unread after read %d", got.UnreadCount)
	}
	// A quiet answer (a routine run with nothing to report) is in the thread
	// but is neither unread nor the preview; a normal one is both.
	quiet, loud := "all fine, 41%", "disk at 97%"
	q := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindAssistantMessage, Status: domain.ItemDone, Text: &quiet,
		Author: domain.Author{Type: domain.AuthorBot}, Data: json.RawMessage(`{"quiet":true}`)}
	if err := s.CreateItem(ctx, &q); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Bot(ctx, b.ID)
	if got.UnreadCount != 0 || domain.Deref(got.LastItemPreview) != "hello" {
		t.Fatalf("after a quiet answer: unread %d preview %q", got.UnreadCount, domain.Deref(got.LastItemPreview))
	}
	q.Data = json.RawMessage(`{}`)
	q.Text = &loud
	if err := s.UpdateItem(ctx, q); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Bot(ctx, b.ID)
	if got.UnreadCount != 1 || domain.Deref(got.LastItemPreview) != loud {
		t.Fatalf("after it became a finding: unread %d preview %q", got.UnreadCount, domain.Deref(got.LastItemPreview))
	}
}

func TestMemorySearch(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	b := newBot(t, s, "mem")
	now := domain.Now()
	for i, c := range []string{"Sam likes espresso in the morning", "The deploy key rotates on Fridays", "Shared: office wifi is slow"} {
		m := domain.Memory{ID: domain.NewID(), Kind: domain.MemoryFact, Content: c, Source: domain.SourceUser, CreatedAt: now, UpdatedAt: now}
		if i < 2 {
			m.BotID = &b.ID
		}
		if err := s.CreateMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.SearchMemories(ctx, "espresso?", MemoryFilter{BotID: b.ID, IncludeShared: true})
	if err != nil || len(res) != 1 {
		t.Fatalf("search: %v %v", res, err)
	}
	res, _ = s.SearchMemories(ctx, "wifi", MemoryFilter{BotID: b.ID, IncludeShared: true})
	if len(res) != 1 || res[0].BotID != nil {
		t.Fatalf("shared search: %v", res)
	}
	res, _ = s.SearchMemories(ctx, "wifi", MemoryFilter{BotID: b.ID})
	if len(res) != 0 {
		t.Fatalf("bot-only search: %v", res)
	}
	m := res
	_ = m
	all, _ := s.Memories(ctx, MemoryFilter{BotID: b.ID})
	all[0].Content = "Sam prefers tea now"
	all[0].UpdatedAt = domain.Now()
	if err := s.UpdateMemory(ctx, all[0]); err != nil {
		t.Fatal(err)
	}
	res, _ = s.SearchMemories(ctx, "tea", MemoryFilter{})
	if len(res) != 1 {
		t.Fatalf("after update: %v", res)
	}
	if err := s.DeleteMemory(ctx, all[0].ID); err != nil {
		t.Fatal(err)
	}
	res, _ = s.SearchMemories(ctx, "tea", MemoryFilter{})
	if len(res) != 0 {
		t.Fatalf("after delete: %v", res)
	}
}

func TestSecretsSealed(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := domain.Now()
	x := domain.Secret{ID: domain.NewID(), Name: "GITHUB_TOKEN", Label: "GitHub", CreatedAt: now, UpdatedAt: now}
	if err := s.CreateSecret(ctx, x, "ghp_abcdef123"); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	s.db.QueryRow(`SELECT sealed FROM secrets`).Scan(&raw)
	if string(raw) == "ghp_abcdef123" || len(raw) == 0 {
		t.Fatal("value not sealed")
	}
	v, err := s.SecretValue(ctx, "GITHUB_TOKEN", now)
	if err != nil || v != "ghp_abcdef123" {
		t.Fatalf("value %q %v", v, err)
	}
	if ValueHint("ghp_0123456789abcdefXY") != "••••XY" || ValueHint("hunter2!") != "••••" {
		t.Fatalf("hints %q %q", ValueHint("ghp_0123456789abcdefXY"), ValueHint("hunter2!"))
	}
	got, _ := s.Secret(ctx, x.ID)
	if got.UseCount != 1 || got.ValueHint != "••••" || got.BotIDs != nil {
		t.Fatalf("meta %+v", got)
	}
	if err := s.CreateSecret(ctx, x, "x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("dup: %v", err)
	}
}

func TestPairingCodes(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := domain.Now()
	s.CreatePairingCode(ctx, "123456", now.Add(10*time.Minute))
	s.CreatePairingCode(ctx, "654321", now.Add(-time.Minute))
	if err := s.UsePairingCode(ctx, "654321", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
	if err := s.UsePairingCode(ctx, "123456", now); err != nil {
		t.Fatal(err)
	}
	if err := s.UsePairingCode(ctx, "123456", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reuse: %v", err)
	}
}

func TestApprovalRequestResolveOnce(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := domain.Now()
	r := domain.ApprovalRequest{ID: domain.NewID(), BotID: "b", ThreadID: "t", Title: "Run ls", Kind: "execute",
		Risk: domain.RiskMedium, State: domain.ApprovalPending, CreatedAt: now}
	if err := s.CreateApprovalRequest(ctx, r, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	r.State = domain.ApprovalAllowed
	r.DecidedAt = &now
	if err := s.ResolveApprovalRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveApprovalRequest(ctx, r); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second resolve: %v", err)
	}
	got, _ := s.ApprovalRequest(ctx, r.ID)
	if got.State != domain.ApprovalAllowed || got.Options == nil {
		t.Fatalf("%+v", got)
	}
}

func TestProvidersAndConnections(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := domain.Now()
	key := "sk-" + "made-up-verysecretvalue9z"
	if err := s.PutProvider(ctx, domain.Provider{ID: "anthropic", Name: "Anthropic", Kind: "anthropic", Enabled: true, CreatedAt: now, UpdatedAt: now}, &key); err != nil {
		t.Fatal(err)
	}
	p, _ := s.Provider(ctx, "anthropic")
	if p.KeyHint != "sk-…ue9z" {
		t.Fatalf("hint %q", p.KeyHint)
	}
	if k, _ := s.ProviderKey(ctx, "anthropic"); k != key {
		t.Fatal("key roundtrip")
	}
	u := "https://mcp.example.com"
	c := domain.Connection{ID: domain.NewID(), ConnectionInput: domain.ConnectionInput{Name: "Ex", Transport: "http", URL: &u},
		Status: "unknown", Auth: "none", CreatedAt: now, UpdatedAt: now}
	if err := s.CreateConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConnectionOAuth(ctx, c.ID, []byte(`{"access_token":"x"}`)); err != nil {
		t.Fatal(err)
	}
	tok, _ := s.ConnectionOAuth(ctx, c.ID)
	if string(tok) != `{"access_token":"x"}` {
		t.Fatalf("oauth %s", tok)
	}
	got, _ := s.Connection(ctx, c.ID)
	if *got.URL != u || got.BotIDs != nil || got.Tools == nil {
		t.Fatalf("%+v", got)
	}
}
