package approvals

import (
	"fmt"
	"strings"
	"unicode"
)

// Visible writes out what a text hides from the eye: characters that turn the
// direction of the line around, that have no width, or that move the cursor.
// A person who allows a command must see the same command that will run. The
// joiners of emoji stay.
func Visible(s string) string {
	if strings.IndexFunc(s, hides) < 0 {
		return s
	}
	var b strings.Builder
	last := ' '
	for _, r := range s {
		if joins := r == 0x200D || r == 0xFE0F; hides(r) && !(joins && last > 0x203B && !unicode.IsLetter(last)) {
			fmt.Fprintf(&b, "\\u{%04X}", r)
		} else {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

func hides(r rune) bool {
	switch {
	case r == '\n', r == '\t':
		return false
	case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Variation_Selector, r):
		return true
	case r == 0x2028, r == 0x2029, r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0, r == 0x2800:
		return true
	}
	return false
}
