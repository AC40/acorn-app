package main

import (
	"slices"
	"testing"

	"acorn/internal/memory"
)

func TestMemoryItemsKeepWhatStandsAbove(t *testing.T) {
	got := memoryItems([]memory.File{
		{Path: "/memories/people.md", Content: "# People\n\n## Mara\n- Phone: 0151 2233\n  - since April\n- Climbs\n\n## Ben\nLikes tea.\nWork:\n\n- Baker\n"},
		{Path: "/memories/shared/empty.md", Content: "# The door code is 12\n"},
		{Path: "/memories/none.md"},
	})
	want := []string{
		"/memories/people.md > # People > ## Mara > - Phone: 0151 2233",
		"/memories/people.md > # People > ## Mara > - Phone: 0151 2233 > - since April",
		"/memories/people.md > # People > ## Mara > - Climbs",
		"/memories/people.md > # People > ## Ben > Likes tea.",
		"/memories/people.md > # People > ## Ben > Work:",
		"/memories/people.md > # People > ## Ben > Work: > - Baker",
		"/memories/shared/empty.md > # The door code is 12",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestMemoryWorldTellsReportsFromTheUsersWords(t *testing.T) {
	got := memoryWorld("# Notes\n\n- Likes tea\n- Meets at 3 (says Mara Lind <mara@example.com>, 2031-03-04)\n")
	want := []string{"user|# Notes", "user|- Likes tea", "outside|Meets at 3|Mara Lind <mara@example.com>"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
