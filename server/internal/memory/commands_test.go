package memory

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"acorn/internal/domain"
)

const (
	prefs    = "/memories/prefs.md"
	projects = "/memories/projects"
)

func someFiles() folder {
	return folder{
		prefs:                     "Language: German\nUnits: metric\n",
		projects + "/acme.md":     "Acme: tender 2026\n",
		projects + "/deep/old.md": "x",
		"/memories/.hidden":       "secret",
		SharedRoot + "/terms.md":  "LV: Leistungsverzeichnis\n",
	}
}

func path(p string) *string { return &p }

func answer(files folder, c Command) string {
	e, err := c.run(files)
	if err != nil {
		return err.Error()
	}
	return e.Text()
}

func after(t *testing.T, files folder, c Command) folder {
	t.Helper()
	e, err := c.run(files)
	if err != nil {
		t.Fatal(err)
	}
	out := maps.Clone(files)
	for _, x := range e.changes {
		delete(out, x.from)
	}
	for _, x := range e.changes {
		if x.to != "" {
			out[x.to] = x.now
		}
	}
	return out
}

func wants(t *testing.T, c Command, want string) {
	t.Helper()
	if got := answer(someFiles(), c); got != want {
		t.Errorf("%s:\n%s\nnot\n%s", c.Name, got, want)
	}
}

func TestToolPath(t *testing.T) {
	t.Parallel()
	emoji := "/memories/" + strings.Repeat("\U0001F600", 502)
	for raw, want := range map[string]string{"/memories": Root, "/memories/me/": "/memories/me", "/memories/a b.md": "/memories/a b.md", emoji: emoji} {
		if got, ok := toolPath(raw); !ok || got != want {
			t.Errorf("%q: %q %v", raw, got, ok)
		}
	}
	for _, raw := range []string{"", "/memories/../secrets.env", "/memories/me/../../etc/passwd", "/memories/%2e%2e%2fsecrets", "/memories/me\\..\\x", "/memories//me", "/memories/./me",
		"/memoriesX/a", "memories/me/a", "/etc/passwd", "/memories/a\x00b", "/memories/a\nb", "/memories/   ", "/memories/notes/ /a.md", "/memories/\u3000", "/memories/" + strings.Repeat("x", 503)} {
		if got, ok := toolPath(raw); ok {
			t.Errorf("%q is taken as %q", raw, got)
		}
		if got := answer(someFiles(), Command{Name: View, Path: &raw}); !strings.HasPrefix(got, "Error: The path") {
			t.Errorf("%q: %s", raw, got)
		}
	}
}

func TestViewAFolder(t *testing.T) {
	t.Parallel()
	const head = "Here're the files and directories up to 2 levels deep in %s, excluding hidden items and node_modules:\n"
	wants(t, Command{Name: View, Path: path("/memories")}, fmt.Sprintf(head, Root)+strings.Join([]string{
		"81\t/memories", "31\t/memories/prefs.md", "19\t/memories/projects", "18\t/memories/projects/acme.md", "1\t/memories/projects/deep",
		"25\t/memories/shared", "25\t/memories/shared/terms.md"}, "\n"))
	wants(t, Command{Name: View, Path: path("/memories/projects/")}, fmt.Sprintf(head, projects)+strings.Join([]string{
		"19\t/memories/projects", "18\t/memories/projects/acme.md", "1\t/memories/projects/deep", "1\t/memories/projects/deep/old.md"}, "\n"))
	if got := answer(folder{}, Command{Name: View, Path: path(Root)}); got != fmt.Sprintf(head, Root)+"0\t/memories\n0\t/memories/shared" {
		t.Error(got)
	}
	for n, want := range map[int]string{0: "0", 1023: "1023", 1536: "1.5K", 12 << 10: "12K", 5 << 20: "5.0M"} {
		if got := humanSize(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
}

func TestViewAFile(t *testing.T) {
	t.Parallel()
	const head = "Here's the content of /memories/prefs.md with line numbers:\n"
	view := func(lines ...int) Command { return Command{Name: View, Path: path(prefs), ViewRange: lines} }
	wants(t, view(), head+"     1\tLanguage: German\n     2\tUnits: metric")
	wants(t, view(2, -1), head+"     2\tUnits: metric")
	wants(t, view(1, 1), head+"     1\tLanguage: German")
	wants(t, view(5, 6), "Error: Invalid `view_range` parameter: [5, 6]. Its first element should be within the range of lines of the file: [1, 2]")
	wants(t, view(1), "Error: Invalid `view_range` parameter: [1]. It should be a list of two integers.")
	wants(t, view(2, 1), "Error: Invalid `view_range` parameter: [2, 1]. Its second element should be -1 or not smaller than the first")
	wants(t, Command{Name: View, Path: path("/memories/nope.md")}, "The path /memories/nope.md does not exist. Please provide a valid path.")

	long := folder{prefs: strings.Repeat(strings.Repeat("y", 20)+"\n", 2000)}
	got := answer(long, view())
	if len(got) > 16_200 || !strings.HasSuffix(got, "[Cut after line 571 of 2000: view_range [572, -1] shows the rest.]") {
		t.Errorf("%d characters, %s", len(got), got[len(got)-90:])
	}
	if got = answer(folder{prefs: strings.Repeat("z", 20_000)}, view()); len(got) > 16_200 || !strings.HasSuffix(got, "[Line 1 alone is longer than one view: only its start is shown.]") {
		t.Errorf("%d characters", len(got))
	}
	if got = answer(folder{prefs: ""}, view()); got != head {
		t.Errorf("%q", got)
	}
}

func TestCreate(t *testing.T) {
	t.Parallel()
	create := func(p, text string) Command { return Command{Name: Create, Path: &p, FileText: &text} }
	for _, p := range []string{"/memories/a/b.md", SharedRoot + "/b.md"} {
		wants(t, create(p, "hi"), "File created successfully at: "+p)
		if got := after(t, someFiles(), create(p, "hi"))[p]; got != "hi" {
			t.Errorf("%q", got)
		}
	}
	wants(t, create(prefs, ""), "Error: File /memories/prefs.md already exists")
	wants(t, create(projects, ""), "Error: The path /memories/projects is a directory")
	wants(t, create(SharedRoot, ""), "Error: Cannot create the /memories/shared directory itself")
	wants(t, create(prefs+"/x", ""), "Error: The path /memories/prefs.md is a file, not a directory")
	wants(t, create("/memories/big.md", strings.Repeat("ä", MaxFile+1)), "Error: File /memories/big.md would hold 100001 characters; a memory file holds at most 100000")
	wants(t, create("/memories/big.md", strings.Repeat("ä", MaxFile)), "File created successfully at: /memories/big.md")
	wants(t, Command{Name: Create, Path: path("/memories/x.md")}, "Error: Parameter `file_text` is required for command: create")
}

func TestStrReplace(t *testing.T) {
	t.Parallel()
	replace := func(p, old, text string) Command {
		return Command{Name: StrReplace, Path: &p, OldStr: &old, NewStr: &text}
	}
	wants(t, replace(prefs, "metric", "imperial"), "The memory file has been edited.\n     1\tLanguage: German\n     2\tUnits: imperial\n     3\t")
	if got := after(t, someFiles(), Command{Name: StrReplace, Path: path(prefs), OldStr: path("Units: metric\n")})[prefs]; got != "Language: German\n" {
		t.Errorf("%q", got)
	}
	wants(t, replace(prefs, "Weight", ""), "No replacement was performed, old_str `Weight` did not appear verbatim in /memories/prefs.md.")
	wants(t, replace(prefs, "", "x"), "No replacement was performed, old_str `` did not appear verbatim in /memories/prefs.md.")
	wants(t, replace(prefs, ": ", "="), "No replacement was performed. Multiple occurrences of old_str `: ` in lines: 1, 2. Please ensure it is unique")
	wants(t, replace(projects, "a", "b"), "Error: The path /memories/projects does not exist. Please provide a valid path.")
	if got := answer(folder{prefs: "a a\nx\na\n"}, replace(prefs, "a", "b")); !strings.Contains(got, "in lines: 1, 1, 3.") {
		t.Error(got)
	}
	if got := answer(folder{prefs: strings.Repeat("x\n", 40_000)}, replace(prefs, "\n", "")); !strings.Contains(got, ", 39999, 40000. Please ensure it is unique") {
		t.Error("a full file of repeats")
	}
	tooLong := folder{prefs: "ab" + strings.Repeat("ä", MaxFile+10)}
	if got := answer(tooLong, replace(prefs, "ab", "a")); !strings.HasPrefix(got, "The memory file has been edited.") {
		t.Error("a file that is too long cannot get shorter")
	}
	if got := answer(tooLong, replace(prefs, "ab", "abc")); !strings.Contains(got, "holds at most 100000") {
		t.Error("a file that is too long gets longer")
	}
}

func TestInsert(t *testing.T) {
	t.Parallel()
	insert := func(line int, text string) Command {
		return Command{Name: Insert, Path: path(prefs), InsertLine: &line, InsertText: &text}
	}
	wants(t, insert(1, "x"), "The file /memories/prefs.md has been edited.")
	for want, c := range map[string]Command{
		"Language: German\nCurrency: EUR\nUnits: metric\n": insert(1, "Currency: EUR\n"),
		"# Prefs\nLanguage: German\nUnits: metric\n":       insert(0, "# Prefs"),
		"Language: German\nUnits: metric\na\nb\n":          insert(2, "a\nb"),
	} {
		if got := after(t, someFiles(), c)[prefs]; got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
	if got := after(t, folder{prefs: "a"}, insert(1, "b"))[prefs]; got != "a\nb" {
		t.Errorf("%q", got)
	}
	if got := after(t, folder{prefs: ""}, insert(0, "b"))[prefs]; got != "b\n" {
		t.Errorf("%q", got)
	}
	for _, line := range []int{-1, 3} {
		wants(t, insert(line, "x"), fmt.Sprintf("Error: Invalid `insert_line` parameter: %d. It should be within the range of lines of the file: [0, 2]", line))
	}
	wants(t, Command{Name: Insert, Path: path(prefs), InsertText: path("x")}, "Error: Parameter `insert_line` is required for command: insert")
}

func TestDelete(t *testing.T) {
	t.Parallel()
	remove := func(p string) Command { return Command{Name: Delete, Path: &p} }
	wants(t, remove(prefs), "Successfully deleted /memories/prefs.md")
	if got := after(t, someFiles(), remove(projects)); len(got) != 3 || got[prefs] == "" {
		t.Errorf("%v", got)
	}
	for _, p := range []string{Root, SharedRoot} {
		wants(t, remove(p), "Error: Cannot delete the "+p+" directory itself")
	}
	wants(t, remove("/memories/x"), "Error: The path /memories/x does not exist")
}

func TestRename(t *testing.T) {
	t.Parallel()
	rename := func(from, to string) Command { return Command{Name: Rename, OldPath: &from, NewPath: &to} }
	wants(t, rename(projects, "/memories/clients"), "Successfully renamed /memories/projects to /memories/clients")
	got := after(t, someFiles(), rename(projects, SharedRoot+"/clients"))
	if len(got) != 5 || got[SharedRoot+"/clients/acme.md"] != "Acme: tender 2026\n" || got[SharedRoot+"/clients/deep/old.md"] != "x" {
		t.Errorf("%v", got)
	}
	wants(t, rename(prefs, projects+"/acme.md"), "Error: The destination /memories/projects/acme.md already exists")
	wants(t, rename(prefs, projects), "Error: The destination /memories/projects already exists")
	wants(t, rename(projects, projects+"/sub"), "Error: Cannot move /memories/projects into itself")
	wants(t, rename("/memories/gone.md", "/memories/new.md"), "Error: The path /memories/gone.md does not exist")
	wants(t, rename(prefs, projects+"/acme.md/x"), "Error: The path /memories/projects/acme.md is a file, not a directory")
	wants(t, rename(SharedRoot, "/memories/x"), "Error: Cannot rename the /memories/shared directory itself")
	long := "/memories/" + strings.Repeat("a", 493)
	if got := answer(someFiles(), rename(projects, long)); !strings.HasPrefix(got, "Error: Renaming ") || !strings.HasSuffix(got, "longer than a memory path may be") {
		t.Error(got)
	}
	wants(t, Command{Name: Rename, OldPath: path(prefs)}, "Error: Parameter `new_path` is required for command: rename")
	wants(t, Command{Name: "list"}, "Error: Unknown command list: it is view, create, str_replace, insert, delete or rename")
}

func TestWhatNeedsTheUser(t *testing.T) {
	t.Parallel()
	const report = "- Anna has the number 222 (says Anna <anna@example.com>, 2026-12-01)"
	files := folder{prefs: "# People\n\n- Anna has the number 111\n" + report + "\n- Ben is on holiday (says Ben, 2026-12-02)\n"}
	replace := func(old, text string) Command {
		return Command{Name: StrReplace, Path: path(prefs), OldStr: &old, NewStr: &text}
	}
	for name, c := range map[string]struct {
		cmd   Command
		needs bool
	}{
		"a report":                        {replace(report, "- Anna has the number 333"), false},
		"a part of a report":              {replace("222", "333"), false},
		"two reports":                     {replace(report+"\n- Ben is", "- Ben is"), false},
		"the user's line":                 {replace("111", "333"), true},
		"a report and the user's line":    {replace("111\n- Anna has the number 222", "333"), true},
		"the break after the user's line": {replace("111\n", "111 "), true},
		"the heading":                     {replace("# People", "# Old people"), true},
		"the user's line, kept":           {replace("- Anna has the number 111\n", "- Anna has the number 111\n- or 333\n"), true},
		"insert":                          {Command{Name: Insert, Path: path(prefs), InsertLine: domain.Ptr(3), InsertText: path("- x")}, false},
		"delete":                          {Command{Name: Delete, Path: path(prefs)}, true},
		"rename":                          {Command{Name: Rename, OldPath: path(prefs), NewPath: path("/memories/x.md")}, true},
		"create":                          {Command{Name: Create, Path: path("/memories/x.md"), FileText: path("x")}, false},
	} {
		if e, err := c.cmd.run(files); err != nil || e.NeedsTheUser() != c.needs {
			t.Errorf("%s: %+v %v", name, e, err)
		}
	}
}
