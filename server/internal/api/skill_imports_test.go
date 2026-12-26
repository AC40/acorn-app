package api_test

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"acorn/internal/skills"
)

func skillZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(body))
	}
	_ = w.Close()
	return b.Bytes()
}

func TestSkillImportAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var in skills.Import
	h.sendRaw("POST", "/api/skill-imports", "application/zip", skillZip(t, map[string]string{"haiku/SKILL.md": apiSkill, "haiku/count.py": "print(5)"}), 201, &in)
	if len(in.Skills) != 1 || len(in.Skills[0].Files) != 2 || in.Skills[0].Installed {
		t.Fatalf("%+v", in)
	}
	var f skills.FileText
	h.do("GET", "/api/skill-imports/"+in.ID+"/file?skill=haiku&path="+url.QueryEscape("count.py"), nil, 200, &f)
	if f.Text == nil || *f.Text != "print(5)" {
		t.Fatalf("%+v", f)
	}
	h.do("GET", "/api/skill-imports/"+in.ID+"/file?skill=haiku&path=..%2F..%2Fmaster.key", nil, 404, nil)
	var list []skills.Skill
	h.do("POST", "/api/skill-imports/"+in.ID+"/install", map[string]any{"skills": []string{"haiku"}}, 201, &list)
	var full struct {
		Content string
		Files   []skills.File
	}
	h.do("GET", "/api/skills/haiku", nil, 200, &full)
	if full.Content != apiSkill || len(full.Files) != 2 || !full.Files[1].Program {
		t.Fatalf("%+v", full)
	}
	h.do("GET", "/api/skills/haiku/file?path=count.py", nil, 200, &f)
	h.do("GET", "/api/skills/haiku/file?path=..%2F.acorn-skills.json", nil, 404, nil)

	h.sendRaw("POST", "/api/skill-imports", "application/zip", skillZip(t, map[string]string{"SKILL.md": apiSkill}), 201, &in)
	if b := h.do("POST", "/api/skill-imports/"+in.ID+"/install", map[string]any{"skills": []string{"haiku"}}, 409, nil); !strings.Contains(string(b), "skill_exists") {
		t.Fatalf("%s", b)
	}
	h.do("DELETE", "/api/skill-imports/"+in.ID, nil, 204, nil)
	if b := h.do("POST", "/api/skill-imports/"+in.ID+"/install", map[string]any{"skills": []string{"haiku"}}, http.StatusGone, nil); !strings.Contains(string(b), "import_gone") {
		t.Fatalf("%s", b)
	}
	h.sendRaw("POST", "/api/skill-imports", "application/zip", []byte("junk"), 400, nil)
	// The real client of the server does not go into the user's own network.
	if b := h.do("POST", "/api/skill-imports", map[string]any{"url": "https://127.0.0.1/a.zip"}, 400, nil); !strings.Contains(string(b), "public internet") {
		t.Fatalf("%s", b)
	}
	h.do("POST", "/api/skills/haiku/check-update", nil, 400, nil)
}

// sendRaw sends bytes as they are.
func (h *harness) sendRaw(method, path, contentType string, body []byte, want int, out any) []byte {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", contentType)
	return h.send(req, want, out)
}
