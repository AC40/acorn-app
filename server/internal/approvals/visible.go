package approvals

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Visible writes out what a text hides from the eye: characters that turn the
// direction of the line around, that have no width, or that move the cursor.
// A person who allows a command must see the same command that will run.
func Visible(s string) string {
	return Unhide(s, func(_, r rune) string { return fmt.Sprintf("\\u{%04X}", r) })
}

// Unhide puts something else in the place of each character that does not
// show. put also gets the character before it that stayed. What an emoji is
// made of stays, but no more than that: many such signs in a row could carry a
// text that nobody sees.
func Unhide(s string, put func(last, r rune) string) string {
	var b strings.Builder
	var last rune
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		same := s[i : i+size]
		i += size
		next, _ := utf8.DecodeRuneInString(s[i:])
		out := same
		if hides(r) && !inEmoji(last, r, next) {
			out = put(last, r)
		}
		if b.WriteString(out); out == same {
			last = r
		}
	}
	return b.String()
}

func hides(r rune) bool {
	switch r {
	case '\n', '\t':
		return false
	case 0x2028, 0x2029, 0x2800:
		return true
	}
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Co, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// inEmoji says whether r is a part of an emoji: the choice between a picture
// and a letter after a sign that has both, or the joiner of two pictures.
func inEmoji(last, r, next rune) bool {
	switch r {
	case 0xFE0E, 0xFE0F:
		keycap := next == 0x20E3 && strings.ContainsRune("0123456789#*", last)
		return keycap || picture(last) || strings.ContainsRune("©®ℹ", last)
	case 0x200D:
		return (picture(last) || last == 0xFE0F) && picture(next)
	}
	return false
}

func picture(r rune) bool {
	return r > 0x203B && r != utf8.RuneError && !unicode.IsLetter(r) && !hides(r)
}
