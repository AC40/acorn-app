package api_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestFindFiles(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	home, err := h.app.Files.EnsureHome(b.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "notes.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Files []struct {
			Path, Root string
			File       struct{ Path string }
			Line       int
		}
	}
	h.do("POST", "/api/files/find", map[string]any{"botId": b.ID, "paths": []string{"notes.md:4", "nope.md", home + "/notes.md", "/etc/passwd"}}, 200, &out)
	if len(out.Files) != 2 || out.Files[0].Line != 4 || out.Files[0].Root != "bot:"+b.ID || out.Files[0].File.Path != "/notes.md" || out.Files[0].Path != "notes.md:4" {
		t.Fatalf("%+v", out)
	}
	h.do("POST", "/api/files/find", map[string]any{"botId": "nobody", "paths": []string{"a"}}, 404, nil)
}

func TestFilesOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	root := "root=bot:" + b.ID
	req, _ := http.NewRequest("PUT", h.srv.URL+"/api/files/content?"+root+"&path=/notes/a.txt", strings.NewReader("hello file"))
	req.Header.Set("Authorization", "Bearer "+h.token)
	h.send(req, 200, nil)
	var entries []domain.FileEntry
	h.do("GET", "/api/files?"+root+"&path=/notes", nil, 200, &entries)
	if len(entries) != 1 || entries[0].Name != "a.txt" || entries[0].Size != 10 {
		t.Fatalf("entries %+v", entries)
	}
	body := h.do("GET", "/api/files/content?"+root+"&path=/notes/a.txt", nil, 200, nil)
	if string(body) != "hello file" {
		t.Fatalf("content %q", body)
	}
	// A path that climbs out ends at the top of the root.
	if top, out := h.do("GET", "/api/files?"+root+"&path=/", nil, 200, nil), h.do("GET", "/api/files?"+root+"&path=../../..", nil, 200, nil); !bytes.Equal(top, out) {
		t.Fatalf("outside %s, top %s", out, top)
	}
	h.do("DELETE", "/api/files?"+root+"&path=/", nil, 400, nil)
	h.do("DELETE", "/api/files?"+root+"&path=/notes", nil, 204, nil)
	h.do("GET", "/api/files?root=elsewhere", nil, 400, nil)
}

// The shared folder exists from the first request on, whatever it asks.
func TestSharedFolderIsThereAtOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	if err := os.RemoveAll(h.app.Files.SharedDir()); err != nil {
		t.Fatal(err)
	}
	var found struct {
		Hits []domain.FileEntry `json:"hits"`
	}
	h.do("GET", "/api/files/search?root=shared&q=x", nil, 200, &found)
	var entries []domain.FileEntry
	h.do("GET", "/api/files?root=shared&path=/", nil, 200, &entries)
	if len(found.Hits) != 0 || len(entries) != 0 {
		t.Fatalf("%+v %+v", found, entries)
	}
}

func (h *harness) upload(name, content string, want int, out any) {
	h.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write([]byte(content))
	mw.Close()
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/uploads", &buf)
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	h.send(req, want, out)
}

func TestUploadIsSentAndRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	var att domain.AttachmentRef
	h.upload("dot.png", "\x89PNG\r\n\x1a\nfake", 201, &att)
	if att.MimeType != "image/png" || att.URL != "/api/uploads/"+att.ID {
		t.Fatalf("attachment %+v", att)
	}
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "look", "attachments": []map[string]string{{"id": att.ID}}}, 201, nil)
	h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
	last := h.fake.Last().Prompts()
	p := last[len(last)-1]
	if len(p.Content) != 2 || p.Content[1].Type != "image" || p.Content[1].MimeType != "image/png" {
		t.Fatalf("prompt content %+v", p.Content)
	}
	got := h.do("GET", att.URL, nil, 200, nil)
	if !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Fatal("upload download")
	}
}

func TestUploadThatIsNotStoredLeavesNoFile(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.away("uploads")
	h.upload("a.txt", "hello", 500, nil)
	if left, _ := os.ReadDir(h.app.Files.UploadsDir()); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestFileSearchOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ann", nil)
	home, err := h.app.Files.EnsureHome(b.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "plan.md"), []byte("secret garden"), 0o644); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Hits []struct{ Path, Snippet string }
	}
	h.do("GET", "/api/files/search?root=bot:"+b.ID+"&q=garden&contents=true", nil, 200, &r)
	if len(r.Hits) != 1 || r.Hits[0].Path != "/plan.md" || r.Hits[0].Snippet != "secret garden" {
		t.Fatalf("hits %+v", r)
	}
}
