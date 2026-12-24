package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"acorn/internal/events"
)

const pdf = `---
name: pdf-tools
description: Fill and merge PDF forms. Use when the user sends a PDF.
license: MIT
metadata:
  author: someone
  version: "1.0"
---

# PDF tools

Use pdftk.
`

func TestParse(t *testing.T) {
	m, err := Parse(pdf)
	if err != nil || m.Name != "pdf-tools" || m.Description != "Fill and merge PDF forms. Use when the user sends a PDF." {
		t.Fatalf("%+v %v", m, err)
	}

	m, err = Parse("---\r\nname: 'quoted'\r\ndescription: \"Say \\\"hi\\\"\" \r\n---\r\nbody")
	if err != nil || m.Name != "quoted" || m.Description != `Say "hi"` {
		t.Fatalf("quoted: %+v %v", m, err)
	}

	m, err = Parse("---\nname: folded\ndescription: >-\n  First line\n  second line.\n---\n")
	if err != nil || m.Description != "First line second line." {
		t.Fatalf("folded: %+v %v", m, err)
	}
	m, err = Parse("---\nname: plain\ndescription: Starts here\n  and goes on.\n---\n")
	if err != nil || m.Description != "Starts here and goes on." {
		t.Fatalf("continued: %+v %v", m, err)
	}

	bad := map[string]string{
		"no frontmatter":   "# Just markdown\n",
		"unclosed":         "---\nname: x\ndescription: y\n",
		"no name":          "---\ndescription: y\n---\n",
		"no description":   "---\nname: x\n---\n",
		"uppercase":        "---\nname: PDF\ndescription: y\n---\n",
		"underscore":       "---\nname: my_skill\ndescription: y\n---\n",
		"double hyphen":    "---\nname: a--b\ndescription: y\n---\n",
		"leading hyphen":   "---\nname: -a\ndescription: y\n---\n",
		"too long":         "---\nname: " + strings.Repeat("a", 65) + "\ndescription: y\n---\n",
		"path in name":     "---\nname: ../etc\ndescription: y\n---\n",
		"long description": "---\nname: x\ndescription: " + strings.Repeat("d", 1025) + "\n---\n",
	}
	for what, c := range bad {
		if _, err := Parse(c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", what, err)
		}
	}
	if !ValidName(strings.Repeat("a", 64)) || !ValidName("a1-b2") || ValidName("") {
		t.Error("ValidName")
	}
}

func TestLibrary(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "skills")
	var events []string
	l := New(dir, pubFunc(func(typ string, data any) {
		events = append(events, typ+":"+data.(map[string]string)["action"])
	}))

	list, err := l.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty list: %v %v", list, err)
	}
	s, err := l.Create(ctx, pdf, SourceBot)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "pdf-tools" || s.Source != SourceBot || s.Path != filepath.Join(dir, "pdf-tools") || s.CreatedAt.IsZero() {
		t.Fatalf("created %+v", s)
	}
	if _, err := l.Create(ctx, pdf, SourceUser); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	// A folder dropped in by hand counts too; broken ones are left out.
	_ = os.MkdirAll(filepath.Join(dir, "hand-made"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "hand-made", FileName), []byte("---\nname: hand-made\ndescription: By hand.\n---\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "broken"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "broken", FileName), []byte("no frontmatter"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "Bad_Name"), 0o755)

	list, _ = l.List(ctx)
	if len(list) != 2 || list[0].Name != "hand-made" || list[0].Source != SourceUser || list[1].Name != "pdf-tools" {
		t.Fatalf("list %+v", list)
	}

	updated := strings.Replace(pdf, "Use pdftk.", "Use qpdf.", 1)
	s2, err := l.Replace(ctx, "pdf-tools", updated)
	if err != nil || s2.Source != SourceBot || !s2.CreatedAt.Equal(s.CreatedAt) {
		t.Fatalf("replace %+v %v", s2, err)
	}
	got, err := l.Get(ctx, "pdf-tools")
	if err != nil || !strings.Contains(got.Content, "qpdf") {
		t.Fatalf("get %+v %v", got, err)
	}
	if _, err := l.Replace(ctx, "hand-made", pdf); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rename through replace: %v", err)
	}
	if _, err := l.Replace(ctx, "nope", strings.Replace(pdf, "pdf-tools", "nope", 1)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("replace missing: %v", err)
	}
	if _, err := l.Get(ctx, "../skills"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get with path: %v", err)
	}
	if err := l.Delete(ctx, "pdf-tools"); err != nil {
		t.Fatal(err)
	}
	if err := l.Delete(ctx, "pdf-tools"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if err := l.Delete(ctx, ".."); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete ..: %v", err)
	}
	want := []string{"skills.changed:created", "skills.changed:updated", "skills.changed:deleted"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events %v", events)
	}
}

func TestRawURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/acme/skills/blob/main/pdf/SKILL.md": "https://raw.githubusercontent.com/acme/skills/main/pdf/SKILL.md",
		"https://github.com/acme/skills/tree/main/pdf":          "https://raw.githubusercontent.com/acme/skills/main/pdf/SKILL.md",
		"https://example.com/x/SKILL.md":                        "https://example.com/x/SKILL.md",
	}
	for in, want := range cases {
		if got, err := RawURL(in); err != nil || got != want {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://example.com/SKILL.md", "file:///etc/passwd", "nonsense"} {
		if _, err := RawURL(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestTokens(t *testing.T) {
	cases := map[string][]string{
		"$pdf-tools fill this":       {"pdf-tools"},
		"use $pdf-tools, then $web.": {"pdf-tools", "web"},
		"it costs $5 and $5.00":      {"5"},
		"echo $HOME and $Pdf":        nil,
		"a$pdf and x$web":            nil,
		"($pdf) and $pdf again":      {"pdf"},
		"$pdf_x is a shell var":      nil,
		"trailing $pdf- hyphen":      {"pdf"},
		"$$pdf":                      nil,
		"line\n$review the diff":     {"review"},
	}
	for in, want := range cases {
		if got := Tokens(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}

type pubFunc func(typ string, data any)

func (f pubFunc) Publish(typ string, data any) events.Event { f(typ, data); return events.Event{} }
