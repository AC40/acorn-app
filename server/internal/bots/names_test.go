package bots

import (
	"strings"
	"testing"
)

func TestHandleFrom(t *testing.T) {
	for name, want := range map[string]string{
		"Ada Lovelace":          "ada-lovelace",
		"Aleksandra Wiśniewska": "aleksandra-wisniewska",
		"Nguyễn Thị Hồng Hạnh":  "nguyen-thi-hong-hanh",
		"Нина":                  "nina",
		"张伟":                    "zhang-wei",
		"🌱":                     "bot",
		"O'Brien":               "obrien",
	} {
		if got := HandleFrom(name); got != want {
			t.Errorf("HandleFrom(%q) = %q, want %q", name, got, want)
		}
	}
	if got := HandleFrom("نور الهدى عبد الرحمن"); got == "bot" || strings.Trim(got, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		t.Errorf("Arabic name gave %q", got)
	}
}

func TestTooLongKeepsWhatWasSaved(t *testing.T) {
	long := strings.Repeat("é", maxName+1)
	if tooLong("name", long, "Ana", maxName) == nil {
		t.Error("a new long name was taken")
	}
	if err := tooLong("name", long, long, maxName); err != nil {
		t.Errorf("a name from before must stay: %v", err)
	}
	if err := tooLong("name", strings.Repeat("é", maxName), "", maxName); err != nil {
		t.Errorf("letters count, not bytes: %v", err)
	}
}
