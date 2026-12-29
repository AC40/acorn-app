package channels

import (
	"strings"
	"testing"
	"time"
)

func TestTelegramLinks(t *testing.T) {
	const craft = "craftdocs://open?spaceId=e880ddd5-9bf9-ecb7-4b1a-a0eaeb4bfcbe&blockId=2AE47F80-EB3B-46EF-90DF-BE17EE952FF6"
	for _, c := range []struct{ name, in, want string }{
		{"https", "see [site](https://e.org).", `see <a href="https://e.org">site</a>.`},
		{"http and capitals", "[a](HTTP://e.org/A)", `<a href="HTTP://e.org/A">a</a>`},
		{"telegram", "[Anna](tg://user?id=42)", `<a href="tg://user?id=42">Anna</a>`},
		{"query and fragment", "[q](https://e.org/s?q=a+b&n=%20#top)", `<a href="https://e.org/s?q=a+b&amp;n=%20#top">q</a>`},
		{"parentheses in the address", "([Go](https://en.wikipedia.org/wiki/Go_(game)))", `(<a href="https://en.wikipedia.org/wiki/Go_(game)">Go</a>)`},
		{"escaped parenthesis", `[a](https://e.org/x\)y)`, `<a href="https://e.org/x)y">a</a>`},
		{"unclosed parenthesis in the address", "[a](https://e.org/(b) end", `<a href="https://e.org/(b">a</a> end`},
		{"later parentheses stay text", "[a](https://e.org/(b) and (c))", `<a href="https://e.org/(b">a</a> and (c))`},
		{"special label", "[Tom & Ann — <Plan> (v2) “x”](https://e.org)", `<a href="https://e.org">Tom &amp; Ann — &lt;Plan&gt; (v2) “x”</a>`},
		{"brackets in the label", `[[draft] a\]b](https://e.org)`, `<a href="https://e.org">[draft] a]b</a>`},
		{"code in the label", "[`a[0`](https://e.org)", `<a href="https://e.org"><code>a[0</code></a>`},
		{"open bracket before", "[ see [a](https://e.org)", `[ see <a href="https://e.org">a</a>`},
		{"title", `[a](https://e.org/x "The (title)")`, `<a href="https://e.org/x">a</a>`},
		{"angle brackets and spaces", "[a](<https://e.org/my file.pdf>)", `<a href="https://e.org/my%20file.pdf">a</a>`},
		{"spaces", "[a](https://e.org/my file (1).pdf)", `<a href="https://e.org/my%20file%20(1).pdf">a</a>`},
		{"quote in the address", `[a](https://e.org/"onx=1)`, `<a href="https://e.org/&#34;onx=1">a</a>`},
		{"two links", "[a](https://a.org), [b](https://b.org)", `<a href="https://a.org">a</a>, <a href="https://b.org">b</a>`},
		{"bold around", "**[a](https://e.org/x**y)**", `<b><a href="https://e.org/x**y">a</a></b>`},
		{"italic around", "_see [a](https://e.org/x_)_", `<i>see <a href="https://e.org/x_">a</a></i>`},
		{"bold inside", "[**a** b](https://e.org)", `<a href="https://e.org"><b>a</b> b</a>`},
		{"picture", "![cat](https://e.org/c.png)", `<a href="https://e.org/c.png">cat</a>`},
		{"picture in a link", "[![cat](https://e.org/c.png)](https://e.org)", `<a href="https://e.org">cat</a>`},
		{"no label", "[](https://e.org)", `<a href="https://e.org">https://e.org</a>`},
		{"mail", "[Ann](mailto:ann@e.org?subject=Hi)", "Ann (ann@e.org)"},
		{"mail with its address as label", "[ann@e.org](mailto:ann@e.org)", "ann@e.org"},

		{"craft", "Added to your [Meeting with Thomas — Baseball Camp (Craft)](" + craft + ") note under 2026.12.29 (Kurze Retro 2026, Regen-Backup, Finanzen).",
			"Added to your Meeting with Thomas — Baseball Camp (Craft) note under 2026.12.29 (Kurze Retro 2026, Regen-Backup, Finanzen)."},
		{"craft in bold", "- **[Note](" + craft + ")** done", "• <b>Note</b> done"},
		{"obsidian with spaces", "[**My** note](obsidian://open?vault=My Vault&file=a (b))", "<b>My</b> note"},
		{"app scheme without slashes", "[call](tel:+49123)", "call"},
		{"app link without label", "[](craftdocs://open?a=1&b=2)", "craftdocs://open?a=1&amp;b=2"},
		{"app link beside a web link", "[a](things:///show?id=1) [b](https://e.org)", `a <a href="https://e.org">b</a>`},

		{"code stays", "`[a](craftdocs://x)`", "<code>[a](craftdocs://x)</code>"},
		{"not a link", "f[0](x) and [a](see: this) and [b] (https://e.org)", "f[0](x) and [a](see: this) and [b] (https://e.org)"},
		{"escaped", `\[a](https://e.org)`, "[a](https://e.org)"},
	} {
		if got := markdownToTelegram(c.in); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestSplitKeepsLinksWhole(t *testing.T) {
	const one = "[Meeting with Thomas — Camp](https://e.org/a_(b)?c=1&d=2) and "
	links := 0
	for _, p := range splitForTelegram(strings.Repeat(one, 300)) {
		if strings.Contains(p.html, "](") {
			t.Fatalf("a link was cut: %q", p.html)
		}
		links += strings.Count(p.html, "<a href=\"https://e.org/a_(b)?c=1&amp;d=2\">Meeting with Thomas — Camp</a>")
	}
	if links != 300 {
		t.Fatalf("%d of 300 links kept", links)
	}
}

func TestUnclosedMarksStayFast(t *testing.T) {
	for _, s := range []string{"[", " *](", "[*", "[a](b:c(", "*[a](", "![", " _[", "_](b:c "} {
		start := time.Now()
		splitForTelegram(strings.Repeat(s, 20000/len(s)))
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%q took %s", s, d)
		}
	}
}
