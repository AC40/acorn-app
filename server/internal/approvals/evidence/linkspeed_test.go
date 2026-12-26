package evidence

import (
	"fmt"
	"math/rand/v2"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The slow way to find addresses, which says what the fast one has to give.
var slowLink = regexp.MustCompile("https?://[^\\s\"<>\\\\`{}|^\\x{7f}-\\x{10ffff}]+")

func slowBare(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return strings.TrimSuffix(u.String(), "/")
}

func sameLinks(t *testing.T, text string) {
	t.Helper()
	var want, got [][]int
	want = slowLink.FindAllStringIndex(text, -1)
	for from := 0; ; {
		start, end, ok := nextLink(text, from)
		if !ok {
			break
		}
		got, from = append(got, []int{start, end}), end
	}
	if !slices.EqualFunc(want, got, slices.Equal[[]int]) {
		t.Fatalf("%q: links at %v, want %v", text, got, want)
	}
	for _, at := range append(want, []int{0, len(text)}) {
		for raw := text[at[0]:at[1]]; raw != ""; raw = raw[:len(raw)-1] {
			if got, want := bareLink(raw), slowBare(raw); got != want {
				t.Fatalf("%q: bare %q, want %q", raw, got, want)
			}
		}
	}
}

func TestLinksAreFoundAsBefore(t *testing.T) {
	t.Parallel()
	parts := []string{"http", "https", "://", "https://", "http://", "HTTP://", "a.example", "A.Example", "/", "//", "/a/b", "?", "?q=1", "&", "=", "#", "#x", "%", "%20", "%2F", "%zz",
		":", ":80", ":x", "@", "u:p@", "[", "]", "::1", "](", ")", "*", "'", "\"", "\\", "`", "{", "}", "|", "^", "~", "-", "_", ".", "..", ",", ";", "!", "+", "$", " ", "\n", "\v", "\t", "\x00", "\x7f", "…", "é", "\xff", "\xe2\x80", "x", "7"}
	r := rand.New(rand.NewPCG(1, 2))
	for range 100000 {
		var b strings.Builder
		for range 1 + r.IntN(10) {
			b.WriteString(parts[r.IntN(len(parts))])
		}
		sameLinks(t, b.String())
	}
}

func FuzzLinks(f *testing.F) {
	f.Add("see https://a.example/x?q=1#top, and http://b.example:80/.")
	f.Fuzz(func(t *testing.T, text string) { sameLinks(t, text) })
}

// What a bot waits for before it opens an address, in a long thread.
func BenchmarkSeenLink(b *testing.B) {
	for _, n := range []int{20, 400} {
		b.Run(fmt.Sprintf("1500 pages of %d links", n), func(b *testing.B) {
			e := newEnv(b)
			e.ReadsMail(e.Bot)
			var s strings.Builder
			for i := range n {
				fmt.Fprintf(&s, "https://docs.example/page/%d some words around it\n", i)
			}
			for range 1500 {
				e.Item("", "", "fetch", s.String(), map[string]string{"url": "https://a.example/x"})
			}
			for b.Loop() {
				e.seenLink(b.Context(), e.Bot.ThreadID)("https://docs.example/page/7")
			}
		})
	}
}
