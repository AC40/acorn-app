package sourcetext

import (
	"fmt"
	"strings"

	"acorn/internal/domain"
)

// maxCells bounds the table of the comparison, which takes 4 bytes a cell.
// Beyond it the whole middle counts as replaced.
const maxCells = 4_000_000

// Diff is a short line diff of two texts: "- " for lines that are gone,
// "+ " for new ones, "@@ line N" before each block. It is cut at max bytes;
// added and removed count all of them.
func Diff(oldText, newText string, max int) (diff string, added, removed int) {
	a := splitLines(oldText)
	b := splitLines(newText)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	type op struct {
		kind byte // ' ', '-', '+'
		text string
		line int // line in the new text
	}
	var ops []op
	if len(am)*len(bm) <= maxCells {
		// Longest common subsequence.
		n, m := len(am), len(bm)
		dp := make([][]int32, n+1)
		for i := range dp {
			dp[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if am[i] == bm[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && am[i] == bm[j]:
				ops = append(ops, op{' ', am[i], pre + j + 1})
				i++
				j++
			case j < m && (i == n || dp[i][j+1] >= dp[i+1][j]):
				ops = append(ops, op{'+', bm[j], pre + j + 1})
				j++
			default:
				ops = append(ops, op{'-', am[i], pre + j + 1})
				i++
			}
		}
	} else {
		for _, l := range am {
			ops = append(ops, op{'-', l, pre + 1})
		}
		for j, l := range bm {
			ops = append(ops, op{'+', l, pre + j + 1})
		}
	}
	var out strings.Builder
	hidden, inBlock := 0, false
	for _, o := range ops {
		switch o.kind {
		case ' ':
			inBlock = false
			continue
		case '+':
			added++
		case '-':
			removed++
		}
		if out.Len() > max {
			hidden++
			continue
		}
		if !inBlock {
			fmt.Fprintf(&out, "@@ line %d\n", o.line)
			inBlock = true
		}
		out.WriteByte(o.kind)
		out.WriteByte(' ')
		out.WriteString(domain.Truncate(o.text, 500))
		out.WriteByte('\n')
	}
	if hidden > 0 {
		fmt.Fprintf(&out, "(… %d more changed lines not shown)\n", hidden)
	}
	return strings.TrimRight(out.String(), "\n"), added, removed
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
