package sourcetext

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const maxText = 256 << 10

func Tidy(text, contains string) string {
	needle := strings.ToLower(contains)
	var lines []string
	for l := range strings.SplitSeq(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && strings.Contains(strings.ToLower(l), needle) {
			lines = append(lines, l)
		}
	}
	text = strings.Join(lines, "\n")
	if len(text) > maxText {
		sum := sha256.Sum256([]byte(text))
		text = Cut(text, maxText) + restMark + hex.EncodeToString(sum[:8]) + ")"
	}
	return text
}

const restMark = "\n(The text goes on. Sum of all of it: "

func Same(old, text string) bool {
	if old == text {
		return true
	}
	kept, _, cut := strings.Cut(text, restMark)
	return cut && kept == old
}

func JSON(s string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(strings.TrimSpace(s)), "", "  ") != nil {
		return s
	}
	return out.String()
}

func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func Size(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
