package acp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripANSIAndMatch(t *testing.T) {
	in := "\x1b[2J\x1b[1;1HVisit\x1b[5Chttps://x.y/z\x1b[0m\r\ncode: \x1b[1mAB12-CD34\x1b[0m"
	got := StripANSI(in)
	if !strings.Contains(got, "https://x.y/z") || !strings.Contains(got, "AB12-CD34") || strings.Contains(got, "\x1b") {
		t.Errorf("%q", got)
	}
	opts := []ConfigSelectOption{{Value: "default", Name: "Default"}, {Value: "opus", Name: "Opus 5.5"}, {Value: "sonnet", Name: "Sonnet 5.5"}}
	for want, exp := range map[string]string{"claude-opus-5-5": "opus", "Sonnet 5.5": "sonnet", "opus": "opus", "default": "default"} {
		if v, _ := matchValue(want, opts); v != exp {
			t.Errorf("%s → %s", want, v)
		}
	}
}

func TestInstructionFilesReplaceALinkAndDoNotFollowIt(t *testing.T) {
	dir, other := t.TempDir(), filepath.Join(t.TempDir(), "AGENTS.md")
	theirs := GeneratedMarker + "\n\nThe bot next door\n"
	if err := os.WriteFile(other, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range InstructionFiles {
		if err := os.Symlink(other, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteInstructionFiles(dir, "Be kind."); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(other); string(b) != theirs {
		t.Errorf("wrote through the link: %s", b)
	}
	for _, name := range InstructionFiles {
		p := filepath.Join(dir, name)
		fi, err := os.Lstat(p)
		b, _ := os.ReadFile(p)
		if err != nil || !fi.Mode().IsRegular() || !strings.Contains(string(b), "Be kind.") {
			t.Errorf("%s: %v %s", name, err, b)
		}
	}
}
