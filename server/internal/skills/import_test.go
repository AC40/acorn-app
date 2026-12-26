package skills

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func md(name string) string {
	return "---\nname: " + name + "\ndescription: Does " + name + ".\n---\n\nUse scripts/run.sh.\n"
}

type item struct {
	name, body string
	mode       fs.FileMode
}

func zipped(t *testing.T, items ...item) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, i := range items {
		h := &zip.FileHeader{Name: i.name, Method: zip.Deflate}
		h.SetMode(max(i.mode, 0o644))
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(i.body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// repository makes what GitHub sends for a branch.
func repository(t *testing.T, commit string, items ...item) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": commit}})
	for _, i := range items {
		h := &tar.Header{Name: "repo-main/" + i.name, Mode: int64(max(i.mode.Perm(), 0o644)), Size: int64(len(i.body)), Typeflag: tar.TypeReg}
		if i.mode&fs.ModeSymlink != 0 {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, i.body, 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = w.Write([]byte(i.body))
		}
	}
	_ = w.Close()
	_ = gz.Close()
	return b.Bytes()
}

// web answers addresses with bodies; what is not there is a 404.
type web map[string][]byte

func (w web) RoundTrip(r *http.Request) (*http.Response, error) {
	b, ok := w[r.URL.String()]
	code := 200
	if !ok {
		code = 404
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}, Request: r}, nil
}

func library(t *testing.T, w web) *Library {
	return New(filepath.Join(t.TempDir(), "skills"), pubFunc(func(string, any) {}), &http.Client{Transport: w})
}

func paths(files []File) (out []string) {
	for _, f := range files {
		out = append(out, f.Path+f.Change)
	}
	return out
}

func TestZipWithAWholeFolder(t *testing.T) {
	ctx := context.Background()
	l := library(t, nil)
	f, err := FromZip(t.Context(), zipped(t, item{"pdf/SKILL.md", md("pdf"), 0}, item{"pdf/scripts/run.sh", "echo hi", 0o755}, item{"pdf/examples/other/SKILL.md", md("other"), 0},
		item{"pdf/logo.png", "\x89PNG\x00", 0}, item{"__MACOSX/pdf/._SKILL.md", "x", 0}, item{"pdf/.DS_Store", "x", 0}))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Skills) != 1 || !slices.Equal(paths(f.Skills[0].Files), []string{"SKILL.md", "examples/other/SKILL.md", "logo.png", "scripts/run.sh"}) {
		t.Fatalf("%+v", f)
	}
	in, err := l.Offer(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	run := in.Skills[0].Files[3]
	if !run.Program || !run.Text || in.Skills[0].Files[0].Program || in.Skills[0].Files[2].Text {
		t.Fatalf("%+v", in.Skills[0].Files)
	}
	if got, err := l.ImportFile(t.Context(), in.ID, "pdf", "scripts/run.sh"); err != nil || *got.Text != "echo hi" || got.Before != nil {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, nil); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(l.Dir(), "pdf", "scripts", "run.sh"))
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("%v %v", fi, err)
	}
	if fi, _ = os.Stat(filepath.Join(l.Dir(), "pdf", "SKILL.md")); fi.Mode().Perm() != 0o644 {
		t.Fatal(fi.Mode())
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, nil); !errors.Is(err, ErrNoImport) {
		t.Fatalf("an import works once: %v", err)
	}
	if des, _ := os.ReadDir(l.Dir()); len(des) != 2 { // the skill and the index
		t.Fatalf("left over: %v", des)
	}
	if s, _ := l.Get(ctx, "pdf"); s.Origin != nil {
		t.Fatal("a file has no address")
	}
	if _, err := l.CheckUpdate(ctx, "pdf"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestZipThatIsNotToBeTrusted(t *testing.T) {
	ok := item{"a/SKILL.md", md("a"), 0}
	many := []item{ok}
	for i := range MaxFiles {
		many = append(many, item{"a/" + strings.Repeat("x", i%200+1) + string(rune('a'+i/200)), "", 0})
	}
	for what, items := range map[string][]item{
		"leads out":        {ok, {"../../etc/cron.d/x", "x", 0}},
		"absolute":         {ok, {"/etc/cron.d/x", "x", 0}},
		"inside then out":  {ok, {"a/../../x", "x", 0}},
		"bomb":             {ok, {"a/zero", strings.Repeat("\x00", MaxFileSize+1), 0}},
		"many large files": {ok, {"a/1", strings.Repeat("a", MaxFileSize), 0}, {"a/2", strings.Repeat("a", MaxFileSize), 0}, {"a/3", strings.Repeat("a", MaxFileSize), 0}},
		"two in one":       {ok, {"a/README.md", "shown", 0}, {"a/readme.md", "installed", 0}},
		"too many files":   many,
		"no skill":         {{"a/readme.md", "x", 0}},
		"a bad skill":      {{"a/SKILL.md", "# no name", 0}},
	} {
		if f, err := FromZip(t.Context(), zipped(t, items...)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %+v %v", what, f, err)
		}
	}
	if _, err := FromZip(t.Context(), []byte("not a zip")); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	// Names that show as something else are left out.
	f, err := FromZip(t.Context(), zipped(t, ok, item{"a/run\u202etxt.sh", "x", 0}, item{"a/b\\c", "x", 0}))
	if err != nil || !slices.Equal(paths(f.Skills[0].Files), []string{"SKILL.md"}) {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestLinksStayInTheFolder(t *testing.T) {
	ln := fs.ModeSymlink | 0o777
	f, err := FromZip(t.Context(), zipped(t, item{"a/SKILL.md", md("a"), 0}, item{"a/docs/real.md", "text", 0}, item{"a/copy.md", "docs/real.md", ln},
		item{"a/passwd", "/etc/passwd", ln}, item{"a/up", "../b/SKILL.md", ln}, item{"a/dir", "docs", ln}, item{"b/SKILL.md", md("b"), 0}))
	if err != nil {
		t.Fatal(err)
	}
	a := f.Skills[0]
	if !slices.Equal(paths(a.Files), []string{"SKILL.md", "copy.md", "docs/real.md"}) || string(a.File("copy.md").Data) != "text" {
		t.Fatalf("%v", paths(a.Files))
	}
	if !slices.Equal(a.LeftOut, []string{"dir", "passwd", "up"}) {
		t.Fatalf("%v", a.LeftOut)
	}
}

func TestRepository(t *testing.T) {
	ctx := context.Background()
	const base = "https://codeload.github.com/acme/tools/tar.gz/"
	v1 := []item{{"README.md", "x", 0}, {"skills/pdf/SKILL.md", md("pdf"), 0}, {"skills/pdf/run.sh", "echo 1", 0o755}, {"skills/pdf/old.txt", "x", 0},
		{"skills/docx/SKILL.md", md("docx"), 0}, {"skills/bad/SKILL.md", "nothing", 0}, {".other/deep/pdf/SKILL.md", md("pdf"), 0}}
	w := web{base + "HEAD": repository(t, "c1", v1...), base + "fix/one": repository(t, "c2", v1...)}
	l := library(t, w)

	f, err := l.FromAddress(ctx, "github.com/acme/tools")
	if err != nil {
		t.Fatal(err)
	}
	in, err := l.Offer(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Skills) != 2 || in.Skills[0].Name != "docx" || in.Skills[1].Folder != "skills/pdf" || in.Origin.Commit != "c1" {
		t.Fatalf("%+v", in)
	}
	if len(in.Problems) != 2 { // the bad one, and a second, different "pdf"
		t.Fatalf("%+v", in.Problems)
	}

	// A branch with a slash in its name, and one folder of it.
	f, err = l.FromAddress(ctx, "https://github.com/acme/tools/tree/fix/one/skills/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Skills) != 1 || f.Origin.Commit != "c2" || f.Origin.URL != "https://github.com/acme/tools/tree/fix/one/skills/pdf" {
		t.Fatalf("%+v", f)
	}
	if g, err := l.FromAddress(ctx, "https://github.com/acme/tools/blob/fix/one/skills/pdf/SKILL.md"); err != nil || len(g.Skills[0].Files) != 3 {
		t.Fatalf("a link to the SKILL.md means its folder: %+v %v", g, err)
	}
	in, _ = l.Offer(t.Context(), f)
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, nil); err != nil {
		t.Fatal(err)
	}
	s, _ := l.Get(ctx, "pdf")
	if s.Origin == nil || s.Origin.Commit != "c2" || s.Origin.Hash == "" {
		t.Fatalf("%+v", s.Origin)
	}

	// Nothing new; then a new version, on top of a change of the user.
	if in, err = l.CheckUpdate(ctx, "pdf"); err != nil || !in.Skills[0].Same || in.Skills[0].Edited {
		t.Fatalf("%+v %v", in, err)
	}
	w[base+"fix/one"] = repository(t, "c3", item{"skills/pdf/SKILL.md", md("pdf"), 0}, item{"skills/pdf/run.sh", "echo 2", 0o755}, item{"skills/pdf/new.txt", "x", 0})
	if _, err := l.Replace(ctx, "pdf", md("pdf")+"mine\n"); err != nil {
		t.Fatal(err)
	}
	if in, err = l.CheckUpdate(ctx, "pdf"); err != nil {
		t.Fatal(err)
	}
	if o := in.Skills[0]; o.Same || !o.Edited || !slices.Equal(paths(o.Files), []string{"SKILL.mdchanged", "new.txtadded", "run.shchanged", "old.txtremoved"}) {
		t.Fatalf("%+v", o)
	}
	if got, _ := l.ImportFile(t.Context(), in.ID, "pdf", "run.sh"); *got.Text != "echo 2" || *got.Before != "echo 1" {
		t.Fatalf("%+v", got)
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, nil); !errors.Is(err, ErrExists) {
		t.Fatalf("it is not replaced without a yes: %v", err)
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, []string{"pdf"}); err != nil {
		t.Fatal(err)
	}
	b, _ := l.Bundle(t.Context(), "pdf")
	if !slices.Equal(paths(b.Files), []string{"SKILL.md", "new.txt", "run.sh"}) {
		t.Fatalf("%v", paths(b.Files))
	}
	if s, _ := l.Get(ctx, "pdf"); s.Origin.Commit != "c3" {
		t.Fatalf("%+v", s.Origin)
	}

	delete(w, base+"fix/one")
	if _, err := l.CheckUpdate(ctx, "pdf"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestOtherAddresses(t *testing.T) {
	ctx := context.Background()
	l := library(t, web{"https://x.example/a.zip": zipped(t, item{"SKILL.md", md("a"), 0}, item{"run.py", "1", 0}), "https://x.example/SKILL.md": []byte(md("b"))})
	if f, err := l.FromAddress(ctx, "https://x.example/a.zip"); err != nil || len(f.Skills[0].Files) != 2 || f.Origin.URL != "https://x.example/a.zip" {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err := l.FromAddress(ctx, "x.example/SKILL.md"); err != nil || f.Skills[0].Name != "b" {
		t.Fatalf("%+v %v", f, err)
	}
	for _, bad := range []string{"http://x.example/a.zip", "https://me:pw@x.example/a.zip", "https://x.example/none", "", "file:///etc/passwd"} {
		if _, err := l.FromAddress(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
