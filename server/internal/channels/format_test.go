package channels

import (
	"strings"
	"testing"
)

func TestMarkdownToTelegram(t *testing.T) {
	cases := []struct{ in, want string }{
		{"**bold** and *it* and `x<y`", "<b>bold</b> and <i>it</i> and <code>x&lt;y</code>"},
		{"snake_case_name stays", "snake_case_name stays"},
		{"a < b & c > d", "a &lt; b &amp; c &gt; d"},
		{"[site](https://e.org/a?b=1&c=2)", `<a href="https://e.org/a?b=1&amp;c=2">site</a>`},
		{"[bad](javascript:alert(1))", "[bad](javascript:alert(1))"},
		{"# Title", "<b>Title</b>"},
		{"- one\n- two", "• one\n• two"},
		{"1. one", "1. one"},
		{"~~gone~~", "<s>gone</s>"},
		{"> quote\n> more", "<blockquote>quote\nmore</blockquote>"},
		{"```go\nfmt.Println(\"<hi>\")\n```", "<pre><code class=\"language-go\">fmt.Println(&#34;&lt;hi&gt;&#34;)</code></pre>"},
		{"```echo hi```\nThen restart.", "<code>echo hi</code>\nThen restart."},
		{"~~~ a`b\nx\n~~~", "<pre>x</pre>"},
		{"2 * 3 * 4", "2 * 3 * 4"},
		{"**unclosed", "**unclosed"},
		{"- [x] done", "☑ done"},
	}
	for _, c := range cases {
		if got := markdownToTelegram(c.in); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestSplitForTelegram(t *testing.T) {
	var b strings.Builder
	b.WriteString("Intro\n\n```\n")
	for i := 0; i < 400; i++ {
		b.WriteString("line of code number something something\n")
	}
	b.WriteString("```\n\nAfter the code.\n\n")
	b.WriteString(strings.Repeat("word ", 2000)) // one very long line
	parts := splitForTelegram(b.String())
	if len(parts) < 5 {
		t.Fatalf("%d parts", len(parts))
	}
	var plain strings.Builder
	for i, p := range parts {
		if n := units(p.html); n > tgMaxLen {
			t.Fatalf("part %d has %d chars", i, n)
		}
		if strings.Count(p.html, "<pre>") != strings.Count(p.html, "</pre>") {
			t.Fatalf("part %d breaks a code block: %q", i, p.html[:100])
		}
		plain.WriteString(p.plain)
	}
	if got := strings.Count(plain.String(), "line of code"); got != 400 {
		t.Fatalf("%d code lines kept", got)
	}
	if got := strings.Count(plain.String(), "word"); got != 2000 {
		t.Fatalf("%d words kept", got)
	}
	if !strings.Contains(parts[len(parts)-1].plain, "word") {
		t.Fatal("order lost")
	}
	if p := splitForTelegram("short"); len(p) != 1 || p[0].html != "short" {
		t.Fatalf("short: %+v", p)
	}
	// "<" grows when it is escaped, 😀 counts twice.
	for _, sign := range []string{"<", "😀", "\""} {
		kept := 0
		for _, p := range splitForTelegram(strings.Repeat(sign, 3500)) {
			if units(p.html) > tgMaxLen {
				t.Fatalf("a part of %s is too long", sign)
			}
			kept += strings.Count(p.plain, sign)
		}
		if kept != 3500 {
			t.Fatalf("%d of 3500 %s kept", kept, sign)
		}
	}
	// A line of code between backticks is not the start of a block.
	for _, p := range splitForTelegram("```ls -la```\n" + strings.Repeat("word ", 1500)) {
		if strings.Contains(p.html, "<pre>") {
			t.Fatalf("text became code: %q", p.html[:60])
		}
	}
}

func TestParseCommand(t *testing.T) {
	for _, c := range []struct{ in, cmd, arg string }{
		{"/start abc", "start", "abc"}, {"/stop", "stop", ""}, {"/stop@acorn_test_bot", "stop", ""},
		{"/stop@other_bot", "", ""}, {"hello", "", ""},
	} {
		cmd, arg := parseCommand(c.in, "Acorn_Test_Bot")
		if cmd != c.cmd || arg != c.arg {
			t.Errorf("%q: %q %q", c.in, cmd, arg)
		}
	}
}

func TestAddresses(t *testing.T) {
	if !matchesAddress("Bot+News@Example.com", []string{"bot+*@example.com"}) || matchesAddress("bot@example.com.evil", []string{"bot@example.com"}) {
		t.Fatal("address match")
	}
	if a := addressesIn(`&quot;Rebecca&quot;&lt;rebecca@zylker.com&gt;, x@y.org`); len(a) != 2 || a[0] != "rebecca@zylker.com" {
		t.Fatalf("addresses %v", a)
	}
}
