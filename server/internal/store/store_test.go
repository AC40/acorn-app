package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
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

func openAt(t *testing.T, path, text string) *Store {
	t.Helper()
	at := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, text) })
	if at < 0 {
		t.Fatalf("no migration has %q", text)
	}
	s, err := openWith(context.Background(), path, NewDevSealer(), migrations[:at])
	if err != nil {
		t.Fatal(err)
	}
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

func TestBotByHandle(t *testing.T) {
	s, ctx := openTest(t), context.Background()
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

func TestMemoryTakesThePlaceOfOthers(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := domain.Now()
	m := domain.Memory{ID: "m", Kind: domain.MemoryFact, Content: "old", Source: domain.SourceUser, CreatedAt: now, UpdatedAt: now}
	report := m
	report.ID, report.Over = "r", "m"
	for _, x := range []domain.Memory{m, report} {
		if err := s.CreateMemory(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	m.Content = "new"
	if _, err := s.db.Exec(`CREATE TRIGGER broken BEFORE UPDATE OF deleted_at ON memories BEGIN SELECT RAISE(ABORT, 'broken'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateMemory(ctx, m, "r"); err == nil {
		t.Fatal("no error")
	}
	if got, err := s.Memory(ctx, "m"); err != nil || got.Content != "old" {
		t.Fatalf("half a change: %+v %v", got, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER broken`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateMemory(ctx, m, "r"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Memories(ctx, MemoryFilter{}); err != nil || len(got) != 1 || got[0].Content != "new" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := s.Memory(ctx, "r"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the report is still there: %v", err)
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
	s.CreatePairingCode(ctx, "123456", domain.RightsChat, now.Add(10*time.Minute))
	s.CreatePairingCode(ctx, "654321", domain.RightsAll, now.Add(-time.Minute))
	if _, err := s.UsePairingCode(ctx, "654321", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
	if rights, err := s.UsePairingCode(ctx, "123456", now); err != nil || rights != domain.RightsChat {
		t.Fatal(err)
	}
	if _, err := s.UsePairingCode(ctx, "123456", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reuse: %v", err)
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

func TestAStatusGivesNoAccessBack(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	ada, bob := newBot(t, s, "ada"), newBot(t, s, "bob")
	now := domain.Now()
	c := domain.Connection{ID: "c", ConnectionInput: domain.ConnectionInput{Name: "C", Transport: "http"}, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	read, err := s.Connection(ctx, "c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetConnectionAccess(ctx, "c", AccessChange{BotID: ada.ID}); err != nil {
		t.Fatal(err)
	}
	read.Status = "ok"
	if err := s.SetConnectionStatus(ctx, read); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Connection(ctx, "c"); err != nil || got.Status != "ok" || !slices.Equal(got.BotIDs, []string{bob.ID}) {
		t.Errorf("status %q, bots %v, want %s alone; %v", got.Status, got.BotIDs, bob.ID, err)
	}
}
