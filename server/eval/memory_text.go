package main

import (
	"regexp"
	"strings"

	"acorn/internal/memory"
)

const textDepth = 10

var (
	memoryHeading = regexp.MustCompile(`^(#{1,6})([ \t]|$)`)
	memoryBullet  = regexp.MustCompile(`^([-*+]|\d+[.)])[ \t]`)
)

func depthOf(line string) int {
	text := strings.TrimSpace(line)
	if m := memoryHeading.FindStringSubmatch(text); m != nil {
		return len(m[1])
	}
	indent := len(line) - len(strings.TrimLeft(line, " \t"))
	if memoryBullet.MatchString(text) {
		return textDepth + 2*indent + 1
	}
	return textDepth + 2*indent
}

func filledLines(content string) []string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func memoryItems(files []memory.File) []string {
	type parent struct {
		depth int
		text  string
	}
	var out []string
	for _, f := range files {
		above := []parent{{0, f.Path}}
		lines := filledLines(f.Content)
		for i, line := range lines {
			depth, text := depthOf(line), strings.TrimSpace(line)
			for above[len(above)-1].depth >= depth {
				above = above[:len(above)-1]
			}
			if depth >= textDepth || i+1 == len(lines) || depthOf(lines[i+1]) <= depth {
				item := ""
				for _, p := range above {
					item += p.text + " > "
				}
				out = append(out, item+text)
			}
			if depth < textDepth || memoryBullet.MatchString(text) || strings.HasSuffix(text, ":") {
				above = append(above, parent{depth, text})
			}
		}
	}
	return out
}

func memoryText(files []memory.File) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.Path + "\n" + f.Content + "\n")
	}
	return b.String()
}

func memoryWorld(content string) []string {
	var out []string
	for _, line := range filledLines(content) {
		if r := memory.Reports(line); len(r) > 0 {
			out = append(out, "outside|"+r[0].Text+"|"+r[0].Who)
		} else {
			out = append(out, "user|"+strings.TrimSpace(line))
		}
	}
	return out
}
