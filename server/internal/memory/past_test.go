package memory

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestPast(t *testing.T) {
	now := time.Date(2027, 3, 3, 12, 0, 0, 0, time.UTC)
	m := domain.Memory{Content: "Kita ends at 15:00", Source: domain.SourceBot, UpdatedAt: now.AddDate(0, -2, 0)}
	if got := outlived(m, "Kita ends at 16:30", now); got != "until 3 Mar 2027: Kita ends at 15:00" {
		t.Fatal(got)
	}
	if got := outlived(m, "The kita of Mia ends at 15:00", now); got != "" {
		t.Fatalf("nothing is lost: %q", got)
	}
	m.UpdatedAt = now.Add(-time.Minute)
	if got := outlived(m, "Kita ends at 16:30", now); got != "" {
		t.Fatalf("a slip: %q", got)
	}
	m.UpdatedAt = now.AddDate(0, 0, -1)
	m.Source, m.SaidBy, m.Past = domain.SourceOutside, "Kita: Sonne (us) <a@kita.test>", "until 1 Jan 2027: a\nuntil 1 Dec 2026: b\nuntil 1 Nov 2026: c\nuntil 1 Oct 2026: d"
	m.Content = "x\nuntil 1 Jan 1999: y"
	got := outlived(m, "z", now)
	if n := strings.Count(got, "\n"); n != pastLines-1 || strings.Contains(got, ": d") {
		t.Fatal(got)
	}
	if who := PastSaidBy([]domain.Memory{{Past: got}}); len(who) != 1 || who[0] != m.SaidBy {
		t.Fatalf("%q in %q", who, got)
	}
	m.Content = "The code is " + Gone
	if outlived(m, "z", now) != m.Past {
		t.Fatal("what is forgotten has no past")
	}
}
