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
)

func TestOnlyAMissingAccountIsCalledMissing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "acorn.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	acc := domain.MailAccount{ID: "a1", Address: "me@home.test", Auth: domain.MailAuthPassword, IMAP: domain.MailServer{Host: "127.0.0.1", Port: 1}, CreatedAt: domain.Now()}
	if err := st.SaveMailAccount(ctx, acc, []byte("x")); err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, nil)
	cfg := func(account string) *domain.EventConfig {
		return &domain.EventConfig{Source: appevents.Email, AccountID: account, Events: []string{"message.received"}}
	}
	if err := s.Normalize(ctx, cfg("a1")); err != nil {
		t.Error(err)
	}
	if err := s.Normalize(ctx, cfg("gone")); err == nil || !strings.Contains(err.Error(), "not there any more") {
		t.Errorf("a missing account: %v", err)
	}
	if _, err := s.Options(ctx, "gone"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the folders of a missing account: %v", err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Normalize(ended, cfg("a1")); !errors.Is(err, context.Canceled) {
		t.Errorf("no answer from the database: %v", err)
	}
}
