package sourcetext

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPathReadsFilesAndListsFolders(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "notes", "a.md"), "hello\n")
	write(t, filepath.Join(home, "notes", "bin"), "\xff\xfe\x00")
	write(t, filepath.Join(home, "deep", "1", "2", "3", "4"), "x")
	if err := os.Mkdir(filepath.Join(home, "none"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("notes/a.md", filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"notes/a.md": "hello\n",
		"link":       "hello\n",
		"notes/bin":  "(binary file, 3 B, sha256 ",
		"notes":      "a.md  6 B  20",
		"none":       "(empty folder)",
	} {
		if got, err := Path(t.Context(), home, rel); err != nil || !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q %v", rel, got, err)
		}
	}
	if got, err := Path(t.Context(), home, "deep"); err != nil || got != "1/\n1/2/\n1/2/3/" {
		t.Errorf("three levels: %q %v", got, err)
	}
	if got, err := Path(t.Context(), home, "."); err != nil || !strings.Contains(got, "\nnotes/a.md  6 B") {
		t.Errorf("home: %q %v", got, err)
	}
	if _, err := Path(t.Context(), home, "nope"); err == nil || err.Error() != "nope does not exist" {
		t.Errorf("missing: %v", err)
	}
	if _, err := Path(t.Context(), filepath.Join(home, "nope"), "."); err == nil {
		t.Error("a missing home")
	}
}

func TestPathStaysInTheHome(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "key"), "SECRET")
	for name, to := range map[string]string{"file": filepath.Join(outside, "key"), "dir": outside} {
		if err := os.Symlink(to, filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"file", "dir", "dir/key", "../" + filepath.Base(outside) + "/key"} {
		if got, err := Path(t.Context(), home, rel); err == nil {
			t.Errorf("%s: %q", rel, got)
		}
	}
}

// The bot swaps a folder for a link while the server reads.
func TestPathCannotBeRaced(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "key"), "SECRET")
	write(t, filepath.Join(home, "real", "key"), "mine")
	if err := os.Symlink(outside, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	// The test waits for the renames to end: the folders are removed after it.
	stop, ended := make(chan struct{}), make(chan struct{})
	defer func() { close(stop); <-ended }()
	go func() {
		defer close(ended)
		at := func(n string) string { return filepath.Join(home, n) }
		for {
			select {
			case <-stop:
				return
			default:
				_ = os.Rename(at("real"), at("d"))
				_ = os.Rename(at("d"), at("real"))
				_ = os.Rename(at("link"), at("d"))
				_ = os.Rename(at("d"), at("link"))
			}
		}
	}()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		if got, _ := Path(t.Context(), home, "d/key"); got == "SECRET" {
			t.Fatal("it read a file outside the home")
		}
		if got, _ := Path(t.Context(), home, "d"); strings.Contains(got, "key  6 B") {
			t.Fatal("it listed a folder outside the home")
		}
	}
}

func TestPathDoesNotWait(t *testing.T) {
	home := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(home, "pipe"), 0o600); err != nil {
		t.Skip(err)
	}
	big, err := os.Create(filepath.Join(home, "big"))
	if err != nil {
		t.Fatal(err)
	}
	defer big.Close()
	if err := big.Truncate(1 << 40); err != nil { // no disk is used, and reading it takes an hour
		t.Skip(err)
	}
	for _, rel := range []string{"pipe", "big"} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		done := make(chan error, 1)
		go func() { _, err := Path(ctx, home, rel); done <- err }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s was read", rel)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: still waiting", rel)
		}
		cancel()
	}
}

func TestPage(t *testing.T) {
	types := map[string]string{"/page": "text/html", "/json": "application/json", "/text": "text/plain", "/image": "image/png"}
	bodies := map[string]string{
		"/page":  `<html><head><title>T</title></head><body><script>x</script><div id=a>One <b>two</b></div><p>Three</p></body></html>`,
		"/json":  `{"a":[1]}`,
		"/text":  "plain",
		"/image": "\x89PNG\xff",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if types[r.URL.Path] == "" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", types[r.URL.Path])
		fmt.Fprint(w, bodies[r.URL.Path])
	}))
	defer srv.Close()
	for _, c := range []struct{ path, selector, want, err string }{
		{path: "/page", want: "One two\nThree"},
		{path: "/page", selector: "#a", want: "One two"},
		{path: "/page", selector: "#b", err: "matched nothing"},
		{path: "/page", selector: "##", err: "is not valid"},
		{path: "/json", want: "{\n\"a\": [\n1\n]\n}"},
		{path: "/json", selector: "#a", err: "is not HTML"},
		{path: "/text", want: "plain"},
		{path: "/image", want: "(binary content, 5 B, sha256 "},
		{path: "/gone", err: "404"},
	} {
		got, err := Page(t.Context(), srv.Client(), srv.URL+c.path, c.selector)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s %s: %v", c.path, c.selector, err)
			}
			continue
		}
		if got = Tidy(got, ""); err != nil || !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %s: %q %v", c.path, c.selector, got, err)
		}
	}
}

func TestTidy(t *testing.T) {
	if got := Tidy("  a \r\n\r\n\tb\n", ""); got != "a\nb" {
		t.Errorf("%q", got)
	}
	if got := Tidy("an Error\nfine\nerror two", "ERROR"); got != "an Error\nerror two" {
		t.Errorf("%q", got)
	}
	long := strings.Repeat("ä", maxText) // two bytes each
	one, two := Tidy(long+"1", ""), Tidy(long+"2", "")
	if one == two || Same(one, two) || !strings.HasPrefix(one, "ää") || len(one) > maxText+100 {
		t.Error("a change behind the cut is lost")
	}
	kept, _, _ := strings.Cut(one, restMark)
	if !Same(kept, one) || Same("other", one) {
		t.Error("a text kept without the mark")
	}
}

func TestDiff(t *testing.T) {
	lines := func(prefix string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%s%d\n", prefix, i)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	for name, c := range map[string]struct {
		old, new, want string
		added, removed int
	}{
		"same":       {"a\nb", "a\nb", "", 0, 0},
		"new":        {"", "a", "@@ line 1\n+ a", 1, 0},
		"all gone":   {"a", "", "@@ line 1\n- a", 0, 1},
		"changed":    {"a\nb\nc", "a\nB\nc", "@@ line 2\n+ B\n- b", 1, 1},
		"two places": {"a\nb\nc\nd\ne", "a\nc\nd\nx\ne", "@@ line 2\n- b\n@@ line 4\n+ x", 1, 1},
	} {
		if got, added, removed := Diff(c.old, c.new, 1000); got != c.want || added != c.added || removed != c.removed {
			t.Errorf("%s: %q +%d -%d", name, got, added, removed)
		}
	}
	got, added, _ := Diff("", lines("l", 500), 100)
	if added != 500 || !strings.Contains(got, "+ l0\n") || strings.Contains(got, "l400") || !strings.Contains(got, "more changed lines not shown") {
		t.Errorf("cut: +%d %q", added, got)
	}
	// Too much for the table of the comparison: all of it counts as replaced.
	if _, added, removed := Diff(lines("a", 2100), lines("b", 2100), 100); added != 2100 || removed != 2100 {
		t.Errorf("large: +%d -%d", added, removed)
	}
}
