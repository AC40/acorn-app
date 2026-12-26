package channels

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Telegram allows 4096 characters per message, counted in UTF-16 units: an
// emoji is two. HTML tags do not count there; counting them here is safe.
const tgMaxLen = 4096

// units is the length of s as Telegram counts it.
func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// tgPart is one message of a split answer.
type tgPart struct {
	html  string // Telegram HTML
	plain string // fallback when Telegram cannot parse the HTML
}

// splitForTelegram turns Markdown into Telegram messages, each under 4096
// characters, split at paragraph or line ends and never inside a code
// block without closing and reopening it.
func splitForTelegram(md string) []tgPart {
	md = strings.TrimSpace(strings.ReplaceAll(md, "\r\n", "\n"))
	if md == "" {
		return nil
	}
	var out []tgPart
	var walk func(text string, limit int)
	walk = func(text string, limit int) {
		for _, chunk := range splitMarkdown(text, limit) {
			h := markdownToTelegram(chunk)
			if units(h) > tgMaxLen {
				walk(chunk, limit/2)
				continue
			}
			out = append(out, tgPart{html: h, plain: chunk})
		}
	}
	walk(md, 3500)
	return out
}

var fenceRe = regexp.MustCompile("^\\s*(```+|~~~+)(.*)$")

// openFence reads the line that starts a code block: its marker and the
// language. ```ls -la``` in one line is no block, only words as code.
func openFence(line string) (mark, lang string, ok bool) {
	m := fenceRe.FindStringSubmatch(line)
	if m == nil || m[1][0] == '`' && strings.Contains(m[2], "`") {
		return "", "", false
	}
	return m[1], strings.TrimSpace(m[2]), true
}

// closesFence reports whether line ends the block that mark has started.
func closesFence(line, mark string) bool {
	m, rest, ok := openFence(line)
	return ok && rest == "" && strings.HasPrefix(m, mark)
}

// splitMarkdown cuts Markdown into chunks of at most limit runes. It cuts
// at blank lines where it can, then at line ends, then at spaces. A code
// block that is cut is closed and reopened.
func splitMarkdown(md string, limit int) []string {
	if utf8.RuneCountInString(md) <= limit {
		return []string{md}
	}
	lines := strings.Split(md, "\n")
	var chunks []string
	var cur []string
	curLen := 0
	fence, fenceOpen := "", ""
	flush := func() {
		if len(cur) == 0 {
			return
		}
		text := strings.Join(cur, "\n")
		if fence != "" {
			text += "\n" + fence
		}
		if strings.TrimSpace(text) != "" {
			chunks = append(chunks, strings.TrimRight(text, "\n"))
		}
		cur, curLen = nil, 0
		if fence != "" {
			cur = []string{fenceOpen}
			curLen = utf8.RuneCountInString(fenceOpen) + 1
		}
	}
	// lastBlank is the index in cur after the last blank line outside code.
	lastBlank := -1
	for _, line := range lines {
		n := utf8.RuneCountInString(line) + 1
		reserve := 0
		if fence != "" {
			reserve = len(fence) + 1
		}
		if curLen+n+reserve > limit && len(cur) > 0 {
			if lastBlank > 0 && lastBlank < len(cur) && fence == "" {
				rest := append([]string(nil), cur[lastBlank:]...)
				cur = cur[:lastBlank]
				flush()
				cur = rest
				curLen = 0
				for _, l := range rest {
					curLen += utf8.RuneCountInString(l) + 1
				}
			} else {
				flush()
			}
			lastBlank = -1
		}
		// A single line longer than the limit is cut at spaces.
		for utf8.RuneCountInString(line)+reserve+curLen+1 > limit && utf8.RuneCountInString(line) > limit/2 {
			room := limit - curLen - reserve - 1
			if room < limit/4 {
				flush()
				room = limit - curLen - reserve - 1
			}
			head, tail := cutAt(line, room)
			cur = append(cur, head)
			curLen += utf8.RuneCountInString(head) + 1
			flush()
			line = tail
		}
		if fence == "" {
			if mark, _, ok := openFence(line); ok {
				fence, fenceOpen = mark, strings.TrimSpace(line)
			}
		} else if closesFence(line, fence) {
			fence, fenceOpen = "", ""
		}
		cur = append(cur, line)
		curLen += utf8.RuneCountInString(line) + 1
		if strings.TrimSpace(line) == "" && fence == "" {
			lastBlank = len(cur)
		}
	}
	fence = "" // the text ends here; an unclosed block stays as written
	flush()
	return chunks
}

// cutAt splits s after at most n runes, at the last space if there is one
// in the second half.
func cutAt(s string, n int) (string, string) {
	if n < 1 {
		n = 1
	}
	r := []rune(s)
	if len(r) <= n {
		return s, ""
	}
	cut := n
	for i := n; i > n/2; i-- {
		if unicode.IsSpace(r[i]) {
			cut = i
			break
		}
	}
	return string(r[:cut]), strings.TrimLeft(string(r[cut:]), " ")
}

var (
	headingRe = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$`)
	bulletRe  = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	numberRe  = regexp.MustCompile(`^(\s*)(\d+)[.)]\s+(.*)$`)
	ruleRe    = regexp.MustCompile(`^\s{0,3}(-\s*){3,}$|^\s{0,3}(\*\s*){3,}$|^\s{0,3}(_\s*){3,}$`)
	quoteRe   = regexp.MustCompile(`^\s{0,3}>\s?(.*)$`)
	taskRe    = regexp.MustCompile(`^\[([ xX])\]\s+(.*)$`)
)

// markdownToTelegram converts Markdown to the HTML subset Telegram takes:
// b, i, s, code, pre, a, blockquote. Everything else is escaped text.
func markdownToTelegram(md string) string {
	lines := strings.Split(md, "\n")
	var b strings.Builder
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if mark, info, ok := openFence(line); ok {
			lang, _, _ := strings.Cut(info, " ")
			var code []string
			j := i + 1
			for ; j < len(lines) && !closesFence(lines[j], mark); j++ {
				code = append(code, lines[j])
			}
			body := html.EscapeString(strings.Join(code, "\n"))
			if safeLang(lang) {
				b.WriteString(`<pre><code class="language-` + lang + `">` + body + "</code></pre>")
			} else {
				b.WriteString("<pre>" + body + "</pre>")
			}
			i = j
			if i < len(lines)-1 {
				b.WriteString("\n")
			}
			continue
		}
		if m := quoteRe.FindStringSubmatch(line); m != nil {
			var q []string
			j := i
			for ; j < len(lines); j++ {
				mm := quoteRe.FindStringSubmatch(lines[j])
				if mm == nil {
					break
				}
				q = append(q, inlineToTelegram(mm[1]))
			}
			b.WriteString("<blockquote>" + strings.Join(q, "\n") + "</blockquote>")
			i = j - 1
			if i < len(lines)-1 {
				b.WriteString("\n")
			}
			continue
		}
		switch {
		case headingRe.MatchString(line):
			b.WriteString("<b>" + inlineToTelegram(headingRe.FindStringSubmatch(line)[1]) + "</b>")
		case ruleRe.MatchString(line):
			b.WriteString("──────────")
		case bulletRe.MatchString(line):
			m := bulletRe.FindStringSubmatch(line)
			item := m[2]
			mark := "•"
			if t := taskRe.FindStringSubmatch(item); t != nil {
				mark, item = "☐", t[2]
				if t[1] != " " {
					mark = "☑"
				}
			}
			b.WriteString(m[1] + mark + " " + inlineToTelegram(item))
		case numberRe.MatchString(line):
			m := numberRe.FindStringSubmatch(line)
			b.WriteString(m[1] + m[2] + ". " + inlineToTelegram(m[3]))
		default:
			b.WriteString(inlineToTelegram(line))
		}
		if i < len(lines)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func safeLang(s string) bool {
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '-' || r == '#' || r == '_') {
			return false
		}
	}
	return s != ""
}

// inlineToTelegram converts inline Markdown: `code`, **bold**, __bold__,
// *italic*, _italic_, ~~strike~~ and [text](url). Unclosed markers stay as
// text.
func inlineToTelegram(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case c == '\\' && i+1 < len(r) && strings.ContainsRune("\\`*_{}[]()#+-.!~>|", r[i+1]):
			b.WriteString(html.EscapeString(string(r[i+1])))
			i += 2
			continue
		case c == '`':
			n := run(r, i, '`')
			if end := findRun(r, i+n, '`', n); end >= 0 {
				b.WriteString("<code>" + html.EscapeString(strings.TrimSpace(string(r[i+n:end]))) + "</code>")
				i = end + n
				continue
			}
		case c == '[':
			if txtEnd := matchBracket(r, i); txtEnd > 0 && txtEnd+1 < len(r) && r[txtEnd+1] == '(' {
				if urlEnd := indexRune(r, txtEnd+2, ')'); urlEnd > 0 {
					url := strings.TrimSpace(string(r[txtEnd+2 : urlEnd]))
					if sp := strings.IndexAny(url, " \t"); sp > 0 {
						url = url[:sp] // drop a "title"
					}
					if safeURL(url) {
						b.WriteString(`<a href="` + html.EscapeString(url) + `">` + inlineToTelegram(string(r[i+1:txtEnd])) + "</a>")
						i = urlEnd + 1
						continue
					}
				}
			}
		case (c == '*' || c == '_') && i+1 < len(r) && r[i+1] == c:
			if c == '_' && i > 0 && isWord(r[i-1]) {
				break
			}
			if end := findDouble(r, i+2, c); end > i+2 {
				b.WriteString("<b>" + inlineToTelegram(string(r[i+2:end])) + "</b>")
				i = end + 2
				continue
			}
		case c == '~' && i+1 < len(r) && r[i+1] == '~':
			if end := findDouble(r, i+2, '~'); end > i+2 {
				b.WriteString("<s>" + inlineToTelegram(string(r[i+2:end])) + "</s>")
				i = end + 2
				continue
			}
		case c == '*' || c == '_':
			if c == '_' && i > 0 && isWord(r[i-1]) {
				break
			}
			if i+1 < len(r) && !unicode.IsSpace(r[i+1]) {
				if end := findSingle(r, i+1, c); end > i+1 {
					b.WriteString("<i>" + inlineToTelegram(string(r[i+1:end])) + "</i>")
					i = end + 1
					continue
				}
			}
		}
		b.WriteString(html.EscapeString(string(c)))
		i++
	}
	return b.String()
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func run(r []rune, i int, c rune) int {
	n := 0
	for i+n < len(r) && r[i+n] == c {
		n++
	}
	return n
}

// findRun finds the next run of exactly n c's at or after i.
func findRun(r []rune, i int, c rune, n int) int {
	for j := i; j < len(r); j++ {
		if r[j] == c {
			k := run(r, j, c)
			if k == n {
				return j
			}
			j += k - 1
		}
	}
	return -1
}

func findDouble(r []rune, i int, c rune) int {
	for j := i; j+1 < len(r); j++ {
		if r[j] == '`' {
			if e := findRun(r, j+1, '`', run(r, j, '`')); e > 0 {
				j = e
				continue
			}
		}
		if r[j] == c && r[j+1] == c && !unicode.IsSpace(r[j-1]) {
			if c == '_' && j+2 < len(r) && isWord(r[j+2]) {
				continue
			}
			return j
		}
	}
	return -1
}

func findSingle(r []rune, i int, c rune) int {
	for j := i; j < len(r); j++ {
		if r[j] == '`' {
			if e := findRun(r, j+1, '`', run(r, j, '`')); e > 0 {
				j = e
				continue
			}
		}
		if r[j] != c {
			continue
		}
		if j+1 < len(r) && r[j+1] == c { // part of a double marker
			j++
			continue
		}
		if unicode.IsSpace(r[j-1]) {
			continue
		}
		if c == '_' && j+1 < len(r) && isWord(r[j+1]) {
			continue
		}
		return j
	}
	return -1
}

func matchBracket(r []rune, i int) int {
	depth := 0
	for j := i; j < len(r); j++ {
		switch r[j] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func indexRune(r []rune, i int, c rune) int {
	for j := i; j < len(r); j++ {
		if r[j] == c {
			return j
		}
	}
	return -1
}

func safeURL(u string) bool {
	l := strings.ToLower(u)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "mailto:") || strings.HasPrefix(l, "tg://")
}
