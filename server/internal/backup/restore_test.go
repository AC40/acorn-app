package backup

import (
	"context"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/store"
	"acorn/internal/vault"
)

// prepared is a data folder with a backup of itself that waits to go in. The
// server is stopped, as it is when a restore goes in.
func prepared(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	b, err := e.Make(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Path(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := Prepare(ctx, PrepareOptions{DataDir: e.data, File: p, ID: b.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Close(); err != nil {
		t.Fatal(err)
	}
}

func apply(t *testing.T, data string) *Outcome {
	t.Helper()
	if err := Apply(context.Background(), ApplyOptions{DataDir: data, Now: time.Now(), Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	return LastRestore(data)
}

func TestRestoreKeepsWhatTheSafetyCopyCannotHold(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	t.Parallel()
	for _, what := range []string{"file", "folder"} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			putFile(t, "note", e.data, "bots", "ada", "note.md")
			prepared(t, e)
			secret := filepath.Join(e.data, "bots", "ada", "private", "only.md")
			putFile(t, "the only copy", secret)
			closed := secret
			if what == "folder" {
				closed = filepath.Dir(secret)
			}
			if err := os.Chmod(closed, 0); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(closed, 0o700)
			o := apply(t, e.data)
			if o.OK || !strings.Contains(o.Message, "bots/ada/private") {
				t.Errorf("outcome: %+v", o)
			}
			if err := os.Chmod(closed, 0o700); err != nil {
				t.Fatalf("it was deleted: %v", err)
			}
			if b, _ := os.ReadFile(secret); string(b) != "the only copy" {
				t.Errorf("content: %q", b)
			}
			if k := kinds(t, e.Service); k != "manual" {
				t.Errorf("a safety copy with holes stays: %s", k)
			}
		})
	}
}

// The key of a server can come from its settings. A backup made there has no
// key in it, and goes in only where the same key is.
func TestRestoreChecksTheKeyWhenItGoesIn(t *testing.T) {
	own, err := vault.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	e := setup(t) // has a key file
	t.Setenv(vault.EnvMasterKey, base64.StdEncoding.EncodeToString(own))
	prepared(t, e)
	if err := os.Unsetenv(vault.EnvMasterKey); err != nil {
		t.Fatal(err)
	}
	if o := apply(t, e.data); o.OK || !strings.Contains(o.Message, "master key") {
		t.Fatalf("outcome: %+v", o)
	}
	k, err := vault.Load(e.data)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), filepath.Join(e.data, dbName), k)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
}

// The sign-in for the copies in another place belongs to the server and stays,
// also when the backup brings another key.
func TestRestoreKeepsTheOffsiteSignIn(t *testing.T) {
	ctx := context.Background()
	other := setup(t)
	b, err := other.Make(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := other.Path(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	e := offsiteEnv(t, newS3Box(t))
	if err := Prepare(ctx, PrepareOptions{DataDir: e.data, File: p, ID: b.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if o := apply(t, e.data); !o.OK {
		t.Fatalf("outcome: %+v", o)
	}
	k, err := vault.Load(e.data)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(e.data, dbName), k)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v, err := st.OpenSetting(ctx, offsiteSecretKey); err != nil || !strings.Contains(v, "a long password") {
		t.Errorf("the sign-in: %q %v", v, err)
	}
	if _, broken, err := st.CheckSealed(ctx); err != nil || broken != 0 {
		t.Errorf("%d values do not open: %v", broken, err)
	}
}
