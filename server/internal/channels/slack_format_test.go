package channels

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The address of a connection holds a ticket. An error says what is wrong
// without it: the text is shown in the apps.
func TestSlackDialErrorHidesTheTicket(t *testing.T) {
	c := &slackClient{http: http.DefaultClient}
	for _, scheme := range []string{"ws", "wss"} {
		_, err := c.dial(context.Background(), scheme+"://127.0.0.1:1/link?ticket=SECRET&app_id=1")
		if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", scheme, err)
		}
	}
}

func TestSlackText(t *testing.T) {
	for in, want := range map[string]string{
		"a &lt;b&gt; &amp;amp;":                       "a <b> &amp;",
		"<https://x.y/z>":                             "https://x.y/z",
		"<https://x.y|x.y> <https://x.y/|x.y>":        "https://x.y https://x.y/",
		"<https://evil.example|bank.example>":         "[bank.example](https://evil.example)",
		"<mailto:a@b.c|a@b.c> <@U1> <#C1|general>":    "a@b.c @U1 #general",
		"<!here> <!subteam^S1|@team> 1 &lt; 2 &gt; 1": "@here @team 1 < 2 > 1",
	} {
		if got := slackText(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestSlackAddresses(t *testing.T) {
	c := &slackClient{base: "https://slack.com/api"}
	for address, want := range map[string]bool{
		"https://files.slack.com/files-pri/T1-F1/x": true, "wss://wss-primary.slack.com/link/?ticket=1": true, "https://slack.com/x": true,
		"http://files.slack.com/x": false, "https://slack.com.evil.example/x": false, "https://notslack.com/x": false,
		"https://files.slack.com@evil.example/x": false, "ws://wss.slack.com/": false, "": false, "file:///etc/passwd": false,
	} {
		if c.ofSlack(address) != want {
			t.Errorf("%s: %v", address, !want)
		}
	}
}
