package acorntools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func TestAttachFile(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Sender", domain.BotPermissions{})
	o := mkBot(t, a, ctx, "Other", domain.BotPermissions{})
	home := a.Files.HomeDir(b.Handle)
	os.MkdirAll(filepath.Join(home, "out"), 0o755)
	os.WriteFile(filepath.Join(home, "out", "report.md"), []byte("# Report v1"), 0o644)
	os.WriteFile(filepath.Join(home, "chart.png"), []byte("\x89PNG\r\n\x1a\nxxxx"), 0o644)
	os.WriteFile(filepath.Join(a.Files.SharedDir(), "team.csv"), []byte("a,b\n1,2\n"), 0o644)
	os.WriteFile(filepath.Join(a.Files.HomeDir(o.Handle), "private.txt"), []byte("not yours"), 0o644)
	os.Mkdir(filepath.Join(home, "dir"), 0o755)

	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	at := find(ts, "attach_file")
	r := call(t, ctx, at, b.ID, map[string]any{"path": "out/report.md", "paths": []string{"~/chart.png", "shared/team.csv"}, "caption": "This week's numbers"})
	if r.IsError || !strings.Contains(text(r), "report.md") {
		t.Fatalf("attach: %s", text(r))
	}
	items, _ := a.Store.ItemsByKind(ctx, b.ThreadID, []domain.ItemKind{domain.KindFiles}, 0, 10)
	if len(items) != 1 {
		t.Fatalf("files items %d", len(items))
	}
	it := items[0]
	var d domain.FilesData
	json.Unmarshal(it.Data, &d)
	if domain.Deref(it.Text) != "This week's numbers" || it.Author.Type != domain.AuthorBot || len(d.Files) != 3 {
		t.Fatalf("item %+v %+v", it, d)
	}
	if d.Files[0].Source != (domain.FileSource{Root: "bot:" + b.ID, Path: "/out/report.md"}) ||
		d.Files[2].Source != (domain.FileSource{Root: "shared", Path: "/team.csv"}) ||
		d.Files[1].MimeType != "image/png" || d.Files[0].URL != "/api/uploads/"+d.Files[0].ID {
		t.Fatalf("files %+v", d.Files)
	}
	// The chat keeps a copy: changing the original does not change it.
	os.WriteFile(filepath.Join(home, "out", "report.md"), []byte("# Report v2, rewritten"), 0o644)
	up, err := a.Store.Upload(ctx, d.Files[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(up.Path); string(got) != "# Report v1" {
		t.Fatalf("copy changed: %q", got)
	}
	// Sent files are news: unread and in the preview.
	got, _ := a.Store.Bot(ctx, b.ID)
	if got.UnreadCount != 1 || domain.Deref(got.LastItemPreview) != "This week's numbers" {
		t.Fatalf("unread %d preview %v", got.UnreadCount, got.LastItemPreview)
	}
	// Found by search: file names and caption.
	hits, _, err := a.Store.SearchItems(ctx, "team.csv", store.SearchFilter{})
	if err != nil || len(hits) != 1 || hits[0].ItemID != it.ID || hits[0].Kind != domain.KindFiles {
		t.Fatalf("search %+v %v", hits, err)
	}

	// Refused: other bots' folders, escapes, folders, missing files, too many. Nothing is sent then.
	for _, args := range []map[string]any{
		{"path": filepath.Join(a.Files.HomeDir(o.Handle), "private.txt")},
		{"path": "../" + o.Handle + "/home/private.txt"},
		{"path": "/etc/hostname"},
		{"paths": []string{"chart.png", "/etc/passwd"}},
		{"path": "dir"},
		{"path": "missing.txt"},
		{"paths": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}},
		{},
	} {
		if r := call(t, ctx, at, b.ID, args); !r.IsError {
			t.Errorf("%v accepted: %s", args, text(r))
		}
	}
	if items, _ := a.Store.ItemsByKind(ctx, b.ThreadID, []domain.ItemKind{domain.KindFiles}, 0, 10); len(items) != 1 {
		t.Fatalf("refused calls sent files: %d items", len(items))
	}

	// Only the caption-less form: the preview names the file.
	call(t, ctx, at, b.ID, map[string]any{"path": "chart.png"})
	got, _ = a.Store.Bot(ctx, b.ID)
	if domain.Deref(got.LastItemPreview) != "Sent chart.png" {
		t.Fatalf("preview %v", got.LastItemPreview)
	}
}

func TestPageTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Pager", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	for _, n := range []string{"page_write", "page_update", "page_read", "page_list", "page_delete"} {
		if find(ts, n) == nil {
			t.Fatalf("missing %s", n)
		}
	}
	r := call(t, ctx, find(ts, "page_list"), b.ID, map[string]any{})
	if !strings.Contains(text(r), "no pages") {
		t.Fatalf("empty list: %s", text(r))
	}
	r = call(t, ctx, find(ts, "page_write"), b.ID, map[string]any{"name": "status", "title": "Status", "format": "html",
		"content": `<h1>Status</h1><div id="now">ok</div>`})
	if r.IsError || !strings.Contains(text(r), "Created") {
		t.Fatalf("write: %s", text(r))
	}
	r = call(t, ctx, find(ts, "page_update"), b.ID, map[string]any{"name": "status", "section": "now", "content": "degraded"})
	if r.IsError || !strings.Contains(text(r), "version 2") {
		t.Fatalf("update: %s", text(r))
	}
	r = call(t, ctx, find(ts, "page_read"), b.ID, map[string]any{"name": "status"})
	if !strings.Contains(text(r), `<div id="now">degraded</div>`) || !strings.Contains(text(r), "version 2 of 2") {
		t.Fatalf("read: %s", text(r))
	}
	r = call(t, ctx, find(ts, "page_read"), b.ID, map[string]any{"name": "status", "version": 1})
	if !strings.Contains(text(r), `>ok<`) {
		t.Fatalf("read v1: %s", text(r))
	}
	r = call(t, ctx, find(ts, "page_update"), b.ID, map[string]any{"name": "nope", "title": "x"})
	if !r.IsError || !strings.Contains(text(r), "no page named") {
		t.Fatalf("update missing: %s", text(r))
	}
	r = call(t, ctx, find(ts, "page_list"), b.ID, map[string]any{})
	if !strings.Contains(text(r), `status · "Status" · html · version 2`) {
		t.Fatalf("list: %s", text(r))
	}
	// page_delete goes through approvals like other deletes; here a rule allows it.
	if err := a.Store.CreateRule(ctx, domain.ApprovalRule{ID: "r1", BotID: &b.ID, Match: domain.RuleMatch{Server: "acorn", Tool: "page_delete"},
		Action: domain.ActionAllow, CreatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	r = call(t, ctx, find(ts, "page_delete"), b.ID, map[string]any{"name": "status"})
	if r.IsError {
		t.Fatalf("delete: %s", text(r))
	}
	if ps, _ := a.Store.Pages(ctx, store.PageFilter{BotID: b.ID}); len(ps) != 0 {
		t.Fatal("not deleted")
	}
}
