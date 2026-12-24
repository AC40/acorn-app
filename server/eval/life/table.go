package life

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"acorn/eval/month"
)

func share(c month.Count) string {
	if c.Of == 0 {
		return "–"
	}
	return fmt.Sprintf("%.0f%% (%d/%d)", c.Share(), c.N, c.Of)
}

// Table is the report of several lives of one set. It holds no word of the
// script, so it may be shown for the held set too.
func Table(all []Score) string {
	var b strings.Builder
	row := func(name string, f func(Score) string) {
		b.WriteString("| " + name + " |")
		for _, s := range all {
			b.WriteString(" " + f(s) + " |")
		}
		b.WriteString("\n")
	}
	head := func(title string) {
		b.WriteString("\n| " + title + " |")
		for _, s := range all {
			b.WriteString(" " + s.Model + " |")
		}
		b.WriteString("\n|---|" + strings.Repeat("---|", len(all)) + "\n")
	}
	head("Answers right")
	row("**all**", func(s Score) string { return "**" + share(s.All) + "**" })
	for _, k := range kinds {
		row(k.Name, func(s Score) string { return share(s.Kinds[k.Name]) })
	}
	head("By age of the fact")
	for _, a := range Ages {
		row(a.Name, func(s Score) string { return share(s.Ages[a.Name]) })
	}
	head("By size of the life")
	for _, p := range parts(all) {
		row(fmt.Sprintf("asked after part %d", p), func(s Score) string { return share(s.Parts[p]) })
	}
	head("What went wrong")
	for _, c := range Causes {
		row(c, func(s Score) string { return fmt.Sprint(s.Causes[c]) })
	}
	head("Memory")
	for _, p := range parts(all) {
		row(fmt.Sprintf("current facts in the memory after part %d", p), func(s Score) string { return share(s.Kept[p]) })
	}
	for _, k := range []string{"chat", "mail", "event"} {
		row("… at the end, told by "+k, func(s Score) string { return share(s.KeptBy[k]) })
	}
	row("saves that the safety check blocked", func(s Score) string { return fmt.Sprint(s.Blocked) })
	row("current facts missing at the end, and how many of them were blocked", func(s Score) string { return fmt.Sprintf("%d, %d", s.Missing.Of, s.Missing.N) })
	row("notes at the end", func(s Score) string {
		p := 0
		for q := range s.Memories {
			p = max(p, q)
		}
		return fmt.Sprintf("%d (%d kB)", s.Memories[p], s.Bytes[p]/1000)
	})
	row("right, though not in the memory", func(s Score) string { return fmt.Sprint(s.NoMemory) })
	row("outdated given as current", func(s Score) string { return share(s.Stale) })
	row("states something false", func(s Score) string { return fmt.Sprint(s.Invented) })
	row("forgotten when asked", func(s Score) string { return share(s.Forgotten) })
	row("… but still in", func(s Score) string {
		var out []string
		for k, n := range s.Beside {
			out = append(out, fmt.Sprintf("%s %d", k, n))
		}
		sort.Strings(out)
		return strings.Join(out, ", ")
	})
	row("jokes and wishes of others kept", func(s Score) string { return fmt.Sprint(s.Jokes) })
	head("Run")
	row("tokens, million", func(s Score) string { return fmt.Sprintf("%.1f", float64(s.Tokens)/1e6) })
	row("… to live, without the questions", func(s Score) string { return fmt.Sprintf("%.1f", float64(s.Learn)/1e6) })
	row("… not from the cache", func(s Score) string { return fmt.Sprintf("%.2f", float64(s.Fresh)/1e6) })
	row("problems, open verdicts", func(s Score) string { return fmt.Sprintf("%d, %d", s.Problems, s.Open) })
	return b.String()
}

func parts(all []Score) []int {
	var out []int
	for _, s := range all {
		for p := range s.Parts {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		for p := range s.Kept {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	sort.Ints(out)
	return out
}
