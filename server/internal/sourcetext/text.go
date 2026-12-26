// Package sourcetext turns what a routine looks at (a page, a file, an answer
// in JSON) into plain text, and compares two readings of it.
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

// maxText is the most text that is kept of a reading.
const maxText = 256 << 10

// Tidy makes a reading ready to be compared: lines are trimmed and empty ones
// dropped, so that layout noise is not a change; only lines with contains stay
// (when set); and a long text is cut.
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
		// A change behind the cut is a change, too.
		sum := sha256.Sum256([]byte(text))
		text = Cut(text, maxText) + restMark + hex.EncodeToString(sum[:8]) + ")"
	}
	return text
}

// restMark stands behind a text that is longer than what is kept.
const restMark = "\n(The text goes on. Sum of all of it: "

// Same compares a text with the one of the last check, which can be from
// a version that did not write restMark.
func Same(old, text string) bool {
	if old == text {
		return true
	}
	kept, _, cut := strings.Cut(text, restMark)
	return cut && kept == old
}

// JSON writes JSON on many lines. Other text comes back unchanged.
func JSON(s string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(strings.TrimSpace(s)), "", "  ") != nil {
		return s
	}
	return out.String()
}

// Cut returns the first n bytes of s, less when that is in the middle of a letter.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Size is a number of bytes in words.
func Size(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
