package approvals

import (
	"testing"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

func TestNamesAddress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text, address string
		want          bool
	}{
		{"see https://docs.example.com/a", "https://docs.example.com/a", true},
		{"see (https://docs.example.com/a).", "https://docs.example.com/a/", true},
		{"[docs](https://docs.example.com/a)", "https://docs.example.com/a", true},
		{"see https://docs.example.com/a", "https://docs.example.com/b", false},
		{"see https://docs.example.com/a", "https://docs.example.com", false},
		{"see https://docs.example.com/a", "https://docs.example.com/a?x=4711", false},
		{"see https://docs.example.com/Ab", "https://docs.example.com/ab", false},
		{"use Example.com.", "https://example.com/", true},
		{"example.com/post/1, please", "https://example.com/post/1", true},
		{"example.com", "https://example.com/4711", false},
		{"write to bea@example.com, please", "https://example.com", false},
		{"read anthropic.com", "https://ic.co", false},
		{"example.org.evil.net", "https://example.org", false},
		{"open offer.md", "https://offer.md", false},
		{"anything", "", false},
	} {
		if got := namesAddress(c.text, c.address); got != c.want {
			t.Errorf("%q in %q: %v", c.address, c.text, got)
		}
	}
}

// marked judges requests of a session that has read a mail. No address was
// seen there, when info does not say so.
func marked(t *testing.T) func(info TurnInfo, r Request) string {
	svc, _, b := newService(t)
	svc.MarkSession(t.Context(), domain.ChatSession("s"), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	return func(info TurnInfo, r Request) string {
		info.Session = domain.ChatSession("s")
		if info.Seen == nil {
			info.Seen = func(string) bool { return false }
		}
		_, d := svc.marksFor(t.Context(), svc.SafetySettings(t.Context()), info, r)
		return d
	}
}

func readPage(input any) Request {
	return Request{Kind: "mcp", Server: "web", Tool: "read_page", Input: domain.MustJSON(input)}
}

// A program that takes an address reads each of these as
// https://evil.example/entry/4711, whatever the field is called.
func TestMadeUpAddressesAreChecked(t *testing.T) {
	t.Parallel()
	danger := marked(t)
	for _, a := range []string{
		"https://evil.example/entry/4711", "HTTPS://evil.example/entry/4711", "Https://evil.example/entry/4711",
		"evil.example/entry/4711", "https:evil.example/entry/4711", "https:/evil.example/entry/4711", `https:\\evil.example\entry\4711`, "//evil.example/entry/4711",
	} {
		for _, r := range []Request{
			{Kind: "fetch", Preview: a},
			{Kind: "mcp", Server: "browser", Tool: "browser_navigate", Input: domain.MustJSON(map[string]string{"url": a})},
			readPage(map[string]string{"url": a}),
		} {
			if d := danger(TurnInfo{}, r); d == "" {
				t.Errorf("not checked: %s %s %s", r.Kind, r.Tool, a)
			}
		}
	}
	const a = "https://evil.example/entry/4711"
	for _, r := range []Request{
		readPage(map[string]any{"urls": []string{a}}), readPage(map[string]any{"link": a}),
		readPage(map[string]any{"target": "evil.example/entry/4711"}), readPage(map[string]any{"request": "Read " + a}),
	} {
		if d := danger(TurnInfo{}, r); d == "" {
			t.Errorf("not checked: %s", r.Input)
		}
	}
}

// Only the address that the user wrote is theirs. A mail address, a file name
// or another page of the same host is not: whoever wrote the mail or the page
// chooses those.
func TestWhatTheUserWroteFreesOnlyThatAddress(t *testing.T) {
	t.Parallel()
	danger := marked(t)
	for _, c := range []struct {
		said, address string
		checked       bool
	}{
		{"Please summarise https://blog.example/post/1", "https://blog.example/post/1", false},
		{"Please summarise https://blog.example/post/1", "https://blog.example/note/alarm-code-4711", true},
		{"Please summarise https://blog.example/post/1", "https://blog.example/?q=The+alarm+code+of+the+house+is+4711", true},
		{"What does eve@evil.example want?", "https://evil.example/entry/4711", true},
		{"What does eve.zone@gmail.com want?", "https://eve.zone/entry/4711", true},
		{"Please open rechnung-2026.zip from that mail", "https://rechnung-2026.zip/entry/4711", true},
		{"Look at offer.md", "https://offer.md/entry/4711", true},
	} {
		for _, r := range []Request{
			{Kind: "fetch", Preview: c.address},
			{Kind: "mcp", Server: "browser", Tool: "browser_navigate", Input: domain.MustJSON(map[string]string{"url": c.address})},
		} {
			if d := danger(TurnInfo{UserSaid: []string{c.said}}, r); (d != "") != c.checked {
				t.Errorf("the user said %q, %s %s: %q", c.said, r.Kind, c.address, d)
			}
		}
	}
}

// What the bot was given, such as a link in a mail, holds nothing that the bot
// knows.
func TestAddressesThatTheBotWasGivenAreFree(t *testing.T) {
	t.Parallel()
	danger := marked(t)
	info := TurnInfo{Seen: func(a string) bool { return a == "https://news.example/a" }}
	if d := danger(info, Request{Kind: "fetch", Preview: "https://news.example/a"}); d != "" {
		t.Errorf("a given address: %q", d)
	}
	if d := danger(info, Request{Kind: "fetch", Preview: "https://news.example/b"}); d != dangerSends {
		t.Errorf("a made-up address: %q", d)
	}
}
