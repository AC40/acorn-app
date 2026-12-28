package diag

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestTheLastLinesStayInMemory(t *testing.T) {
	var file bytes.Buffer
	logs, log := NewLogs(&file, slog.LevelInfo)
	for i := range keep + 5 {
		log.Info("line", "times", i)
	}
	log.Debug("small step")
	es := logs.entries()
	if len(es) != keep || es[0].attrs[0].Value.Int64() != 5 || es[keep-1].attrs[0].Value.Int64() != keep+4 {
		t.Fatalf("%d lines, first %+v, last %+v", len(es), es[0], es[len(es)-1])
	}
	if n := strings.Count(file.String(), "\n"); n != keep+5 {
		t.Fatalf("%d lines went to the file", n)
	}
	logs.SetDetailed(true)
	log.Debug("small step")
	logs.SetDetailed(false)
	log.Debug("small step")
	if n := strings.Count(file.String(), "small step"); n != 1 {
		t.Fatalf("the level changed nothing: %d", n)
	}
}

func TestCleanTakesOutWhatIsPrivate(t *testing.T) {
	c := NewCleaner(func(s string) string { return strings.ReplaceAll(s, "hunter2", "[secret:Bank of Tom]") }, []string{"oak-server", "tom", "Luna", "Luna Lovegood", "Bücherwurm", "ab"})
	for in, want := range map[string]string{
		"dial tcp 192.168.1.20:443: connect: connection refused":                     "dial tcp [address]: connect: connection refused",
		"dial tcp [2001:db8::17]:443: i/o timeout":                                   "dial tcp [address]: i/o timeout",
		"dial tcp [::1]:7777: refused":                                               "dial tcp [address]: refused",
		"dial tcp [fd00::5]:443: x":                                                  "dial tcp [address]: x",
		"dial tcp [fe80::1]:22: refused":                                             "dial tcp [address]: refused",
		"[2a01::1]:443":                                                              "[address]",
		"from fe80::1%eth0: x, 2a01:4f8:1::, ::ffff:10.0.0.4 and ::1.":               "from [address]: x, [address], [address] and [address].",
		"card aa:bb:cc:dd:ee:ff":                                                     "card [address]",
		"lookup keller-nas on [fd00::1]:53: no such host":                            "lookup [name] on [address]: no such host",
		"lookup keller-nas: no such host":                                            "lookup [name]: no such host",
		"x509: certificate is valid for keller-nas, tom-pc, not oak":                 "x509: certificate is valid for [name]",
		"the key wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY is wrong":                  "the key [removed] is wrong", // gitleaks:allow
		"anthropic/claude-sonnet-4 sent application/octet-stream":                    "anthropic/claude-sonnet-4 sent application/octet-stream",
		"hooks/0123456789abcdef0123456789abcdef failed":                              "hooks/[removed] failed",
		"addr:2001:db8::17: refused, peer:::1":                                       "addr:[address]: refused, peer:[address]",
		"Luna Lovegood waits for Luna":                                               "[name] waits for [name]",
		"lookup imap.example.com on 127.0.0.53:53: no such host":                     "lookup [name] on [address]: no such host",
		`Post "https://api.example.com/v1/x?key=abc": EOF`:                           "Post […]: EOF",
		"see https://example.com/a?b=c now":                                          "see [address] now",
		"open /home/tom/Taxes 2025/letter to Ann.pdf: no such file or directory":     "open [path]: no such file or directory",
		"mail to ann.b@example.co.uk was refused":                                    "mail to [address] was refused",
		"the password is hunter2":                                                    "the password is [secret]",
		"token acd_9fK2mQ81xLrT5vWz0AbC refused":                                     "token [removed] refused",
		"Luna and Bücherwurm on OAK-SERVER; Tom's; automat":                          "[name] and [name] on [name]; [name]'s; automat",
		`the agent said "Your test result is positive" and stopped`:                  "the agent said […] and stopped",
		`cut off: {"text":"half a sentence`:                                          "cut off: { […]: […]",
		"bot 01JGXV5T3M8Q2W4E6R8T0YABCD is gone":                                     "bot #0YABCD is gone",
		"call +49 151 23456789":                                                      "call [number]",
		"exit status 1 after 12 tries in 0.3.0":                                      "exit status 1 after 12 tries in 0.3.0",
		"context deadline exceeded":                                                  "context deadline exceeded",
		"http: TLS handshake error from 10.0.0.4:51822: remote error: tls: bad cert": "http: TLS handshake error from [address]: remote error: tls: bad cert",
		"two\nlines":     "two lines",
		"at 23:52:18 ok": "at 23:52:18 ok",
	} {
		if got := c.Text(in); got != want {
			t.Errorf("%q\n  is   %q\n  want %q", in, got, want)
		}
	}
	if n := len([]rune(c.Text(strings.Repeat("word ", 500)))); n > maxValue+1 {
		t.Errorf("a long text has %d characters", n)
	}
}

func TestAnUnknownKeyIsHidden(t *testing.T) {
	logs, log := NewLogs(&bytes.Buffer{}, slog.LevelInfo)
	log.With("folder", "Divorce").Warn("engine: x", "bot", "01JGXV5T3M8Q2W4E6R8T0YABCD", "routine", "Call the lawyer", "answer", "yes, she knows",
		"err", errors.New("exit status 1"), "ms", 12, "id", "20261224-030000-auto")
	log.WithGroup("mail").Info("y", "err", "Dear Ann")
	text := Text([]Section{{"Counts", []string{"bots: 2"}}}, logs, NewCleaner(nil, nil))
	for _, w := range []string{"Counts\n  bots: 2\n\nLog\n", " WARN engine: x folder=[hidden] bot=#0YABCD routine=[hidden] answer=[hidden] err=exit status 1 ms=12 id=20261224-030000-auto\n", "mail.err=[hidden]"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in\n%s", w, text)
		}
	}
}

func TestTheTextStaysSmall(t *testing.T) {
	logs, log := NewLogs(&bytes.Buffer{}, slog.LevelInfo)
	for i := range keep {
		log.Info("x", "times", i, "err", strings.Repeat("word ", 100))
	}
	text := Text(nil, logs, NewCleaner(nil, nil))
	if len(text) > maxLog+100 || !strings.Contains(text, fmt.Sprintf("times=%d ", keep-1)) || strings.Contains(text, "times=0 ") {
		t.Fatalf("%d bytes", len(text))
	}
}

func TestTheRelayTakesAsMuchAsTheReportCanHold(t *testing.T) {
	relay, err := os.ReadFile("../../../feedback/relay.js")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`\bdiagnostics: ([\d_]+)`).FindSubmatch(relay)
	if found == nil {
		t.Fatal("relay.js names no limit for the diagnostics")
	}
	if n, err := strconv.Atoi(strings.ReplaceAll(string(found[1]), "_", "")); err != nil || n != relayDiagnosticsLimit {
		t.Errorf("relay.js takes %s, the report counts on %d", found[1], relayDiagnosticsLimit)
	}
}
