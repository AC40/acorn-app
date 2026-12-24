// Package mailtext makes readable text of mail bodies.
package mailtext

import (
	"html"
	"regexp"
	"strings"
)

var (
	blockTags  = regexp.MustCompile(`(?i)</?(p|div|br|tr|table|h[1-6]|ul|ol|blockquote|pre|hr|section|article|header|footer)\b[^>]*>`)
	liTag      = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	dropBlocks = regexp.MustCompile(`(?is)<(script|style|head|title)\b[^>]*>.*?</(script|style|head|title)>`)
	quoteBlock = regexp.MustCompile(`(?is)<blockquote\b[^>]*>.*</blockquote>`)
	quoteTag   = regexp.MustCompile(`(?i)</?blockquote\b[^>]*>`)
	zohoQuote  = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*(zmail_extra|gmail_quote|moz-cite-prefix)[^"]*"[^>]*>.*$`)
	linkTag    = regexp.MustCompile(`(?is)<a\b[^>]*href="(https?://[^"]+)"[^>]*>(.*?)</a>`)
	anyTag     = regexp.MustCompile(`(?s)<[^>]+>`)
	manyBlank  = regexp.MustCompile(`\n{3,}`)
	spaces     = regexp.MustCompile(`[ \t\x{00a0}]+`)
)

// FromHTML turns an HTML mail body into plain text. Quoted history
// (blockquotes, the quote blocks of common mail apps) is left out.
func FromHTML(h string) string {
	if !strings.Contains(h, "<") {
		return TrimQuoted(h)
	}
	h = dropBlocks.ReplaceAllString(seen(h), "")
	h = zohoQuote.ReplaceAllString(h, "")
	h = quoteBlock.ReplaceAllString(h, "")
	return TrimQuoted(plain(h))
}

// Whole turns an HTML mail body into plain text with everything in it, also
// quoted history ("> " in front) and forwarded mails.
func Whole(h string) string {
	if !strings.Contains(h, "<") {
		return strings.TrimSpace(h)
	}
	h = strings.NewReplacer("\x01", "", "\x02", "").Replace(dropBlocks.ReplaceAllString(seen(h), ""))
	h = quoteTag.ReplaceAllStringFunc(h, func(m string) string {
		if m[1] == '/' {
			return "<br>\x02<br>"
		}
		return "<br>\x01<br>"
	})
	depth := 0
	var out []string
	for _, l := range strings.Split(plain(h), "\n") {
		switch l {
		case "\x01":
			depth++
		case "\x02":
			depth = max(0, depth-1)
		default:
			if depth > 0 {
				l = strings.TrimSpace(strings.Repeat("> ", min(depth, 5)) + l)
			}
			out = append(out, l)
		}
	}
	return strings.TrimSpace(manyBlank.ReplaceAllString(strings.Join(out, "\n"), "\n\n"))
}

func plain(h string) string {
	h = linkTag.ReplaceAllStringFunc(h, func(m string) string {
		sm := linkTag.FindStringSubmatch(m)
		text := strings.TrimSpace(anyTag.ReplaceAllString(sm[2], ""))
		if text == "" || text == sm[1] {
			return sm[1]
		}
		return text + " (" + sm[1] + ")"
	})
	h = liTag.ReplaceAllString(h, "\n• ")
	h = blockTags.ReplaceAllString(h, "\n")
	h = anyTag.ReplaceAllString(h, "")
	h = html.UnescapeString(h)
	lines := strings.Split(h, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spaces.ReplaceAllString(l, " "))
	}
	return strings.TrimSpace(manyBlank.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

var (
	wroteLine = regexp.MustCompile(`(?i)^(on .{4,200} wrote:|am .{4,200} schrieb .{1,200}:|le .{4,200} a écrit\s?:|.{0,120}<[^>]+@[^>]+> (wrote|schrieb):?)\s*$`)
	origLine  = regexp.MustCompile(`(?i)^-{2,}\s*(original message|ursprüngliche nachricht|forwarded message|weitergeleitete nachricht)\s*-{2,}\s*$`)
	headerish = regexp.MustCompile(`(?i)^(from|von):\s.+`)
)

// OwnWords is what the writer of a plain text wrote: without quoted lines,
// also when the answer stands below them. "" when nothing else is there.
func OwnWords(t string) string {
	var own []string
	for _, l := range strings.Split(strings.ReplaceAll(t, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(l)
		if origLine.MatchString(s) {
			break
		}
		if !strings.HasPrefix(s, ">") && !wroteLine.MatchString(s) {
			own = append(own, l)
		}
	}
	t = strings.TrimSpace(strings.Join(own, "\n"))
	if first, _, _ := strings.Cut(t, "\n"); headerish.MatchString(first) {
		return ""
	}
	return TrimQuoted(t)
}

// TrimQuoted cuts plain text at the start of quoted history: "On … wrote:",
// "-----Original Message-----", a block of "> " lines at the end, or an
// Outlook-style "From: …" header block after the text.
func TrimQuoted(t string) string {
	t = strings.ReplaceAll(t, "\r\n", "\n")
	lines := strings.Split(t, "\n")
	cut := len(lines)
	for i, l := range lines {
		s := strings.TrimSpace(l)
		if i > 0 && (wroteLine.MatchString(s) || origLine.MatchString(s)) {
			cut = i
			break
		}
		if i > 0 && headerish.MatchString(s) && i+1 < len(lines) && strings.Contains(strings.ToLower(strings.Join(lines[i+1:min(i+4, len(lines))], " ")), ":") &&
			(i == 0 || strings.TrimSpace(lines[i-1]) == "" || strings.HasPrefix(strings.TrimSpace(lines[i-1]), "_")) {
			cut = i
			break
		}
	}
	lines = lines[:cut]
	// Drop trailing "> " lines and blank lines.
	for len(lines) > 0 {
		s := strings.TrimSpace(lines[len(lines)-1])
		if s == "" || strings.HasPrefix(s, ">") {
			lines = lines[:len(lines)-1]
			continue
		}
		break
	}
	out := strings.TrimSpace(strings.Join(lines, "\n"))
	if out == "" {
		return strings.TrimSpace(t) // everything was "quoted": keep it all
	}
	return out
}
