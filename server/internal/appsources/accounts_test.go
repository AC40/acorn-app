package appsources

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/vault"
)

// A trigger is paused when its account is gone. A database that does not answer
// is no reason for that.
func TestOnlyAMissingAccountIsARefusedSignIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	key, err := vault.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := vault.New(key)
	if err != nil {
		t.Fatal(err)
	}
	path := storetest.File(t, filepath.Join(t.TempDir(), "acorn.db"))
	st, err := store.Open(ctx, path, sealer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SaveEventAccount(ctx, domain.EventAccount{ID: "a1", Source: appevents.GitHub, Name: "octo", CreatedAt: domain.Now()}, "token"); err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, nil)
	cfg := func(account string) domain.EventConfig {
		return domain.EventConfig{Source: appevents.GitHub, AccountID: account, Repos: []string{"a/b"}, Events: []string{"issue.opened"}}
	}
	if _, err := s.Read(ctx, "", cfg("gone"), nil); !errors.Is(err, appevents.ErrSignIn) || !strings.Contains(err.Error(), "removed") {
		t.Errorf("a missing account: %v", err)
	}
	c := cfg("gone")
	if err := s.Normalize(ctx, &c); err == nil || !strings.Contains(err.Error(), "not there any more") {
		t.Errorf("a missing account: %v", err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Read(ended, "", cfg("a1"), nil); !errors.Is(err, context.Canceled) || errors.Is(err, appevents.ErrSignIn) {
		t.Errorf("no answer from the database: %v", err)
	}
	c = cfg("a1")
	if err := s.Normalize(ended, &c); !errors.Is(err, context.Canceled) {
		t.Errorf("no answer from the database: %v", err)
	}
	if _, err := s.Connect(ended, AccountInput{Source: appevents.GitHub, SecretID: "x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("no answer from the database: %v", err)
	}

	// The key of the server is another one: the user has to sign in again.
	other, err := vault.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if sealer, err = vault.New(other); err != nil {
		t.Fatal(err)
	}
	st2, err := store.Open(ctx, path, sealer)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if _, err := New(st2, nil, nil).Read(ctx, "", cfg("a1"), nil); !errors.Is(err, appevents.ErrSignIn) || !strings.Contains(err.Error(), "octo") {
		t.Errorf("a token that cannot be opened: %v", err)
	}
}
