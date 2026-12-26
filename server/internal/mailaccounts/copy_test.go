package mailaccounts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/mailbox"
)

// A copy of the layout before Bcc keeps its mails and reads the drafts anew.
func TestCopyGetsTheNewColumn(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mail.db")
	c, err := openCopyAt(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	fs := []mailbox.Folder{{Name: "INBOX", Role: mailbox.RoleInbox}, {Name: "Drafts", Role: mailbox.RoleDrafts}}
	if err := c.setFolders(ctx, "a", fs); err != nil {
		t.Fatal(err)
	}
	for i, f := range fs {
		if _, err := c.add(ctx, "a", f.Name, []mailbox.Message{{UID: 7, Key: f.Name, Subject: f.Name}}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if err := c.saveFolder(ctx, "a", folderState{Folder: fs[i], Status: mailbox.Status{Validity: 5, UIDNext: 8, Messages: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.db.Exec(`ALTER TABLE mails DROP COLUMN bcc; PRAGMA user_version = 2;`); err != nil {
		t.Fatal(err)
	}
	c.db.Close()
	if c, err = openCopyAt(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer c.db.Close()
	l, err := c.folders(ctx, "a")
	if err != nil || len(l) != 2 || l[0].Validity != 5 || l[1].Validity != 0 {
		t.Fatalf("%+v %v", l, err)
	}
	if in, _, _ := c.places(ctx, "a", "INBOX"); len(in) != 1 {
		t.Error("the inbox was forgotten")
	}
	if dr, _, _ := c.places(ctx, "a", "Drafts"); len(dr) != 0 {
		t.Error("the drafts are not read anew")
	}
}

// The copy is only thrown away when it is of no use.
func TestCopyIsMadeAnewOnlyWhenItIsUseless(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, Folder, "mail.db")
	c, err := openCopy(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.setState(ctx, "a", copyState{Complete: true}); err != nil {
		t.Fatal(err)
	}
	c.db.Close()
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := openCopy(stopped, dir); err == nil {
		t.Fatal("no error")
	}
	again := func(kept bool) {
		t.Helper()
		c, err := openCopy(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.state(ctx, "a").Complete; got != kept {
			t.Errorf("kept: %v, want %v", got, kept)
		}
		if err := c.setState(ctx, "a", copyState{Complete: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.db.Exec(`PRAGMA user_version = 99`); err != nil {
			t.Fatal(err)
		}
		c.db.Close()
	}
	again(true)
	again(false) // another layout
	if c, err = openCopy(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := c.db.Exec(`DROP TABLE places; PRAGMA user_version = 0`); err != nil {
		t.Fatal(err)
	}
	c.db.Close()
	again(false) // half made
	if err := os.WriteFile(path, []byte(strings.Repeat("no database ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	again(false)
}
