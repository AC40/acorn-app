package store

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
)

type otherKey struct{ *DevSealer }

func (o otherKey) Open([]byte) ([]byte, error) { return nil, os.ErrInvalid }

func TestCheckSealedKnowsEverySealedValue(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := domain.Now()
	b := newBot(t, s, "ada")
	key := "sk-made-up"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	kinds := 0
	check := func() {
		t.Helper()
		kinds++
		if total, broken, err := s.CheckSealed(ctx); err != nil || total != kinds || broken != 0 {
			t.Fatalf("%d of %d broken, want %d; %v", broken, total, kinds, err)
		}
	}
	must(s.CreateSecret(ctx, domain.Secret{ID: "s", Name: "S", CreatedAt: now, UpdatedAt: now}, "x"))
	check()
	must(s.CreateConnection(ctx, domain.Connection{ID: "c", ConnectionInput: domain.ConnectionInput{Name: "C", Transport: "http"}, CreatedAt: now, UpdatedAt: now}))
	must(s.SetConnectionOAuth(ctx, "c", []byte("x")))
	check()
	must(s.PutProvider(ctx, domain.Provider{ID: "p", Name: "P", CreatedAt: now, UpdatedAt: now}, &key))
	check()
	must(s.SaveRoutineTriggers(ctx, "r", []domain.Trigger{{ID: "t", Type: domain.TriggerWebhook}}, now))
	must(s.SetTriggerKey(ctx, "t", "x", ""))
	check()
	must(s.SetTriggerSigningSecret(ctx, "t", "x"))
	check()
	must(s.SaveEventAccount(ctx, domain.EventAccount{ID: "e", Source: "github", CreatedAt: now}, "x"))
	check()
	must(s.SaveMailAccount(ctx, domain.MailAccount{ID: "m", CreatedAt: now, UpdatedAt: now}, []byte("x")))
	check()
	must(s.AddForgotten(ctx, Forgotten{ID: "f", BotID: b.ID, Words: []string{"5093"}, At: now}))
	check()
	for _, k := range []string{"meetings_joiner", "meetings_feeds", "meetings_cal", "ntfy_token", "voice_print", "calendar_account:a", "backup:offsite_secrets"} {
		must(s.SealSetting(ctx, k, "x"))
		check()
	}
	s.sealer = otherKey{}
	if total, broken, err := s.CheckSealed(ctx); err != nil || total != kinds || broken != kinds {
		t.Fatalf("with another key %d of %d are broken, want %d; %v", broken, total, kinds, err)
	}
}

func TestDatabaseInAFolderWithSpecialCharacters(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "a#b?c%41 ü")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "acorn.db")
	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	newBot(t, s, "ada")
	dst := filepath.Join(dir, "copy.db")
	if err := Snapshot(ctx, path, dst); err != nil {
		t.Fatal(err)
	}
	if n, _, err := CountFile(ctx, dst); err != nil || n.Bots != 1 {
		t.Fatalf("%+v %v", n, err)
	}
	var mode string
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode %q %v", mode, err)
	}
}

func TestEverySealedColumnIsCheckedAfterARestore(t *testing.T) {
	s := openTest(t)
	got, err := list(t.Context(), s.db, scanText, `SELECT m.name || '.' || c.name FROM sqlite_schema m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND m.name NOT LIKE '%\_fts%' ESCAPE '\' AND (c.type = 'BLOB' OR c.name LIKE '%sealed') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, c := range sealedColumns {
		want = append(want, c[0]+"."+c[1])
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the database seals %v, and sealedColumns has %v", got, want)
	}
}

func TestDevSealerIsOnlyInTests(t *testing.T) {
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if strings.HasSuffix(filepath.Dir(path), "test") || path == filepath.Join("..", "..", "internal", "store", "devsealer.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if strings.Contains(string(b), "DevSealer") {
			t.Errorf("%s uses the key that everybody can read in the source", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
