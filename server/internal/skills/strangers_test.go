package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// offered is an open import of a zip with these files.
func offered(t *testing.T, l *Library, items ...item) Import {
	t.Helper()
	f, err := FromZip(t.Context(), zipped(t, items...))
	if err != nil {
		t.Fatal(err)
	}
	in, err := l.Offer(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// A folder that is refused gives back only the room it took: links to one
// large file must not make room for more than all skills of a source may have.
func TestLinksMakeNoRoomForMoreSkills(t *testing.T) {
	t.Parallel()
	var items []item
	for i := range 6 {
		dir := fmt.Sprintf("a%d/", i)
		items = append(items, item{dir + "SKILL.md", md(fmt.Sprintf("a%d", i)), 0}, item{dir + "big", strings.Repeat("a", 1<<20), 0})
		for n := range 20 {
			items = append(items, item{fmt.Sprintf("%slink%d", dir, n), "big", fs.ModeSymlink | 0o777})
		}
	}
	for i := range 7 {
		dir := fmt.Sprintf("b%d/", i)
		items = append(items, item{dir + "SKILL.md", md(fmt.Sprintf("b%d", i)), 0})
		for n := range 3 {
			items = append(items, item{fmt.Sprintf("%sf%d", dir, n), strings.Repeat("b", 3<<20), 0})
		}
	}
	if f, err := FromZip(t.Context(), zipped(t, items...)); !errors.Is(err, errTooBig) {
		t.Fatalf("%d skills, %v", len(f.Skills), err)
	}
}

// A zip can name the same packed bytes again and again. Links are read no
// further than a path can be long.
func TestLinksInAZipAreNotUnpacked(t *testing.T) { // alone: it counts the memory of the whole program
	items := []item{{"a/SKILL.md", md("a"), 0}, {"a/link0", strings.Repeat("\x00", MaxFileSize), fs.ModeSymlink | 0o777}}
	data := shareBody(t, zipped(t, items...), "a/link0", 3000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f, err := FromZip(t.Context(), data)
	if err != nil || len(f.Skills[0].LeftOut) != 3000 {
		t.Fatalf("%v", err)
	}
	runtime.ReadMemStats(&after)
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 500 {
		t.Errorf("%d MB for a zip of %d KB", mb, len(data)>>10)
	}
}

// What counts is what is unpacked, however small the zip is.
func TestAZipIsUnpackedUpToALimit(t *testing.T) {
	t.Parallel()
	data := shareBody(t, zipped(t, item{"a/SKILL.md", md("a"), 0}, item{"a/file0", strings.Repeat("a", 1<<10), 0}), "a/file0", 20)
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for most, want := range map[int64]error{32 << 10: nil, 8 << 10: errTooBig} {
		if _, err := find(t.Context(), zipArchive{r, most}, ""); !errors.Is(err, want) {
			t.Errorf("%d bytes: %v", most, err)
		}
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := FromZip(gone, data); !errors.Is(err, context.Canceled) {
		t.Errorf("nobody waits for it any more: %v", err)
	}
}

func TestZipWithTooManySkills(t *testing.T) {
	t.Parallel()
	var items []item
	for i := range maxFound + 1 {
		items = append(items, item{fmt.Sprintf("s%d/SKILL.md", i), md(fmt.Sprintf("s%d", i)), 0})
	}
	if _, err := FromZip(t.Context(), zipped(t, items...)); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "more than 100 skills") {
		t.Fatal(err)
	}
	if f, err := FromZip(t.Context(), zipped(t, items[1:]...)); err != nil || len(f.Skills) != maxFound {
		t.Fatalf("%d %v", len(f.Skills), err)
	}
}

// shareBody adds entries to the list of a zip that point to the packed bytes
// of the entry name.
func shareBody(t *testing.T, data []byte, name string, n int) []byte {
	t.Helper()
	end := bytes.LastIndex(data, []byte("PK\x05\x06"))
	size, at := binary.LittleEndian.Uint32(data[end+12:]), binary.LittleEndian.Uint32(data[end+16:])
	list := data[at : at+size]
	var one []byte
	for rest := list; len(rest) > 0; {
		l := 46 + int(binary.LittleEndian.Uint16(rest[28:])) + int(binary.LittleEndian.Uint16(rest[30:])) + int(binary.LittleEndian.Uint16(rest[32:]))
		if string(rest[46:46+binary.LittleEndian.Uint16(rest[28:])]) == name {
			one = rest[:l]
		}
		rest = rest[l:]
	}
	out := append(slices.Clone(data[:at]), list...)
	for i := 1; i < n; i++ {
		e := slices.Clone(one)
		copied := fmt.Sprintf("%s%0*d", name[:len(name)-1], 1, i)
		binary.LittleEndian.PutUint16(e[28:], uint16(len(copied)))
		out = append(out, append(append(slices.Clone(e[:46]), copied...), e[46+len(name):]...)...)
	}
	tail := slices.Clone(data[end:])
	count := binary.LittleEndian.Uint16(tail[10:]) + uint16(n-1)
	binary.LittleEndian.PutUint16(tail[8:], count)
	binary.LittleEndian.PutUint16(tail[10:], count)
	binary.LittleEndian.PutUint32(tail[12:], uint32(len(out))-at)
	return append(out, tail...)
}

// A skill with a SKILL.md that is not valid is still there: an import shows
// it as installed and can replace it, and nothing is installed without that.
func TestABrokenSkillIsRepairedByAnImport(t *testing.T) {
	t.Parallel()
	l := library(t, nil)
	put(t, filepath.Join(l.Dir(), "pdf", "SKILL.md"), "nothing")
	put(t, filepath.Join(l.Dir(), "pdf", "old.txt"), "x")
	in := offered(t, l, item{"docx/SKILL.md", md("docx"), 0}, item{"pdf/SKILL.md", md("pdf"), 0})
	if s := in.Skills[1]; !s.Installed || s.Same || !slices.Equal(paths(s.Files), []string{"SKILL.mdchanged", "old.txtremoved"}) {
		t.Fatalf("%+v", s)
	}
	if got, err := l.ImportFile(t.Context(), in.ID, "pdf", "SKILL.md"); err != nil || got.Before == nil || *got.Before != "nothing" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"docx", "pdf"}, nil); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	if list, _ := l.List(t.Context()); len(list) != 0 {
		t.Fatalf("installed although one was refused: %+v", list)
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"docx", "pdf"}, []string{"pdf"}); err != nil {
		t.Fatal(err)
	}
	if list, _ := l.List(t.Context()); len(list) != 2 {
		t.Fatalf("%+v", list)
	}
}

// What goes with the old folder is in the list, also what no import can hold.
func TestAnUpdateNamesEverythingItRemoves(t *testing.T) {
	t.Parallel()
	l := library(t, nil)
	dir := filepath.Join(l.Dir(), "pdf")
	put(t, filepath.Join(dir, "SKILL.md"), md("pdf"))
	put(t, filepath.Join(dir, ".git", "HEAD"), "x")
	put(t, filepath.Join(dir, ".DS_Store"), "x")
	put(t, filepath.Join(dir, "data.bin"), strings.Repeat("x", MaxFileSize+1))
	if err := os.Symlink("/etc/hosts", filepath.Join(dir, "hosts")); err != nil {
		t.Fatal(err)
	}
	in := offered(t, l, item{"pdf/SKILL.md", md("pdf") + "new", 0})
	if got := paths(in.Skills[0].Files); !slices.Equal(got, []string{"SKILL.mdchanged", ".git/removed", "data.binremoved", "hostsremoved"}) {
		t.Fatalf("%v", got)
	}
	if got, err := l.ImportFile(t.Context(), in.ID, "pdf", ".git/"); err != nil || got != (FileText{}) {
		t.Fatalf("%+v %v", got, err)
	}
	for i := range 2 * MaxFiles {
		put(t, filepath.Join(dir, "node_modules", fmt.Sprint(i)), "x")
	}
	in = offered(t, l, item{"pdf/SKILL.md", md("pdf") + "new", 0})
	if got := paths(in.Skills[0].Files); !slices.Contains(got, "node_modules/removed") || len(got) > 2*MaxFiles+10 {
		t.Fatalf("%d entries", len(got))
	}
}

// A text from outside is shown with the characters that hide in it.
func TestHiddenCharactersAreShown(t *testing.T) {
	t.Parallel()
	l := library(t, nil)
	body := "---\r\nname: pdf\r\ndescription: Nice\U000E0041\r\n---\r\nBe kind.\u200b\u034f\U000E0053"
	in := offered(t, l, item{"SKILL.md", "\ufeff" + body, 0})
	got, err := l.ImportFile(t.Context(), in.ID, "pdf", "SKILL.md")
	if err != nil || *got.Text != "---\nname: pdf\ndescription: Nice\\u{E0041}\n---\nBe kind.\\u{200B}\\u{034F}\\u{E0053}" {
		t.Fatalf("%q %v", *got.Text, err)
	}
	if in.Skills[0].Description != "Nice\\u{E0041}" {
		t.Fatalf("%q", in.Skills[0].Description)
	}
	// What is installed is the file as it came.
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(l.Dir(), "pdf", "SKILL.md")); string(b) != "\ufeff"+body {
		t.Fatalf("%q", b)
	}
}

func TestAnUpdateThatIsNotValidSaysSo(t *testing.T) {
	t.Parallel()
	const at = "https://codeload.github.com/acme/tools/tar.gz/HEAD"
	w := web{at: repository(t, "c1", item{"pdf/SKILL.md", md("pdf"), 0}, item{"docx/SKILL.md", md("docx"), 0})}
	l := library(t, w)
	f, err := l.FromAddress(t.Context(), "github.com/acme/tools")
	if err != nil {
		t.Fatal(err)
	}
	in, err := l.Offer(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, nil); err != nil {
		t.Fatal(err)
	}
	w[at] = repository(t, "c2", item{"pdf/SKILL.md", "---\nname: pdf\n---\n", 0}, item{"docx/SKILL.md", md("docx"), 0})
	if _, err := l.CheckUpdate(t.Context(), "pdf"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "no description") {
		t.Fatal(err)
	}
	w[at] = repository(t, "c3", item{"docx/SKILL.md", md("docx"), 0})
	if _, err := l.CheckUpdate(t.Context(), "pdf"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "no longer at its address") {
		t.Fatal(err)
	}
}

// A folder that nobody may write to can be moved away but not removed.
func TestASkillIsReplacedAlthoughItsOldFolderStays(t *testing.T) {
	t.Parallel()
	l := library(t, nil)
	locked := filepath.Join(l.Dir(), "pdf", "locked")
	put(t, filepath.Join(l.Dir(), "pdf", "SKILL.md"), md("pdf"))
	put(t, filepath.Join(locked, "a.txt"), "x")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		left, _ := filepath.Glob(filepath.Join(l.Dir(), ".new-*", "locked"))
		for _, p := range append(left, locked) {
			_ = os.Chmod(p, 0o755)
		}
	})
	f, err := FromZip(t.Context(), zipped(t, item{"pdf/SKILL.md", md("pdf") + "new", 0}))
	if err != nil {
		t.Fatal(err)
	}
	f.Origin = &Origin{URL: "https://example.com/pdf.zip"}
	in, err := l.Offer(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	list, err := l.InstallImport(t.Context(), in.ID, []string{"pdf"}, []string{"pdf"})
	if err != nil || list[0].Origin == nil {
		t.Fatalf("%+v %v", list, err)
	}
}
