package secrets

import (
	"path/filepath"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/vault"
)

func TestOneUnreadableSecretFailsTheWholeScrubber(t *testing.T) {
	path := storetest.File(t, filepath.Join(t.TempDir(), "a.db"))
	open := func(key byte) *store.Store {
		t.Helper()
		sealer, err := vault.New(append(make([]byte, 31), key))
		if err != nil {
			t.Fatal(err)
		}
		st, err := store.Open(t.Context(), path, sealer)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return st
	}
	add := func(st *store.Store, name string) {
		t.Helper()
		if err := st.CreateSecret(t.Context(), domain.Secret{ID: name, Name: name, CreatedAt: domain.Now()}, "hunter2-"+name); err != nil {
			t.Fatal(err)
		}
	}
	old := open(1)
	add(old, "LOST")
	old.Close()
	st := open(2)
	add(st, "KEPT")
	if v, err := st.SecretValue(t.Context(), "KEPT", domain.Now()); err != nil || v != "hunter2-KEPT" {
		t.Fatal(v, err)
	}
	if s, err := Scrubber(t.Context(), st); err == nil || s != nil {
		t.Errorf("LOST would go out unhidden: %v", err)
	}
}
