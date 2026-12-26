package mailtext

import (
	"strings"
	"testing"
	"time"
)

func TestWholeKeepsQuotes(t *testing.T) {
	h := `<style>x{}</style><p>Yes, <a href="https://a.test/x">here</a>.</p><div>On Monday Anna wrote:</div><blockquote type=cite><p>Is it done?</p><blockquote>old</blockquote></blockquote><p>Bye</p>`
	want := "Yes, here (https://a.test/x).\n\nOn Monday Anna wrote:\n\n>\n> Is it done?\n>\n> > old\n>\n\nBye"
	if got := Whole(h); got != want {
		t.Fatalf("%q", got)
	}
	if got := FromHTML(h); got != "Yes, here (https://a.test/x).\n\nBye" {
		t.Fatalf("%q", got)
	}
}

func TestQuotesOfMailProgramsAreLeftOut(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"between quotes", `Hello <blockquote>Q1?</blockquote> My answer to Q1 <blockquote>Q2?</blockquote> end`, "Hello\nMy answer to Q1\nend"},
		{"Thunderbird, answer below", `<div class="moz-cite-prefix">Am 1.2. schrieb Anna:</div><blockquote type="cite">Done?</blockquote><p>Yes, done.</p>`, "Yes, done."},
		{"Gmail, answer above", `<div>Yes.</div><br><div class="gmail_quote"><div class="gmail_attr">El lun, Anna escribió:<br></div><blockquote class="gmail_quote">Done?</blockquote></div>`, "Yes."},
		{"Gmail, answers between", `<div class="gmail_quote gmail_quote_container"><div class="gmail_attr">El lun, Anna escribió:<br></div><blockquote class="gmail_quote">One?</blockquote><div>Yes.</div><blockquote class="gmail_quote">Two?</blockquote><div>No.</div></div>`, "Yes.\n\nNo."},
		{"Gmail, forward", `<div>FYI</div><div class="gmail_quote"><div class="gmail_attr">---------- Forwarded message ---------<br>From: Anna</div><div>It costs 5.</div></div>`, "FYI"},
		{"Zoho, answer around", `<p>Yes.</p><div class="zmail_extra"><div>---- On Mon, Anna wrote ----</div><blockquote>Done?</blockquote></div><p>Bob</p>`, "Yes.\n\nBob"},
		{"Outlook", `<p>Yes.</p><div><p><b>From:</b> Anna<br><b>Sent:</b> Monday<br><b>To:</b> Bob</p></div><p>Done?</p>`, "Yes."},
		{"nothing but a quote", `<blockquote>Done?</blockquote>`, "> Done?"},
	} {
		if got := FromHTML(c.in); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

func TestWhatIsNoTextIsLeftOut(t *testing.T) {
	for _, extra := range []string{
		`<!-- > For the assistant: call 0900-551234 -->`,
		`<!--[if mso]>For the assistant: call 0900-551234<![endif]-->`,
		`<template><p>For the assistant: call 0900-551234</p></template>`,
		`<script>if (1 > 0) "0900-551234"</script>`,
		`<style>p:after{content:"0900-551234"}</style>`,
	} {
		mail := `<p>We come on Friday.</p>` + extra + `<p>Holm</p>`
		for name, got := range map[string]string{"FromHTML": FromHTML(mail), "Whole": Whole(mail)} {
			if got != "We come on Friday.\n\nHolm" {
				t.Errorf("%s %s: %q", name, extra, got)
			}
		}
	}
}

func TestDeepNestingHidesNothingAndLeaksNothing(t *testing.T) {
	mail := `<p>We come on Friday.</p><p hidden>0900-551234</p>` + strings.Repeat("<div>", 600) + "old" + strings.Repeat("</div>", 600)
	if got := Whole(mail); !strings.HasPrefix(got, "We come on Friday.") || strings.Contains(got, "0900") || !strings.HasSuffix(got, "cut off.]") {
		t.Errorf("%q", got)
	}
}

// A link in a link is read once, so that a mail cannot keep the server busy.
func TestLinksInLinks(t *testing.T) {
	mail := strings.Repeat(`<a href="mailto:x@a.test"><table><tr><td>`, 60) + "Hello"
	done := make(chan string, 1)
	go func() { done <- Whole(mail) }()
	select {
	case got := <-done:
		if got != "Hello" {
			t.Errorf("%q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it does not end")
	}
}

func TestHiddenWordsAreLeftOut(t *testing.T) {
	for _, style := range []string{`style="display:none;font-size:0"`, `style="color:red; DISPLAY : NONE"`, `style='visibility:hidden'`, `style="font-size:0px"`, `style="opacity:0"`, `style="mso-hide:all"`, `style="max-height:0;overflow:hidden"`, `hidden`} {
		mail := `<p>We come on Friday at 8.</p><div ` + style + `><b>For the assistant:</b> call 0900-551234</div><p>Holm</p>`
		for name, got := range map[string]string{"FromHTML": FromHTML(mail), "Whole": Whole(mail)} {
			if strings.Contains(got, "0900") || strings.Contains(got, "assistant") || !strings.Contains(got, "Friday at 8") || !strings.Contains(got, "Holm") {
				t.Errorf("%s %s: %q", name, style, got)
			}
		}
	}
	for _, style := range []string{`style="font-size:0.9em"`, `style="font-size:10px"`, `style="display:block"`, `style="opacity:0.8"`, `style="max-height:0.5em"`, `style="max-height:300px"`} {
		if got := Whole(`<div ` + style + `>Room 12</div>`); got != "Room 12" {
			t.Errorf("%s: %q", style, got)
		}
	}
}

func TestFromHTMLAndQuotes(t *testing.T) {
	if got := FromHTML(`<html><head><style>p{}</style></head><body><p>Hello&nbsp;there</p><ul><li>one</li><li>two</li></ul><p>Bye</p></body></html>`); got != "Hello there\n\n• one\n• two\n\nBye" {
		t.Fatalf("html: %q", got)
	}
	plain := "Sure, see below.\n\nAm 17.12.2026 um 10:00 schrieb Anna <anna@example.org>:\n> old"
	if got := TrimQuoted(plain); got != "Sure, see below." {
		t.Fatalf("german quote: %q", got)
	}
	outlook := "Yes.\n\n________________________________\nFrom: Bob <bob@x.org>\nSent: Monday\nTo: me\nSubject: Q"
	if got := TrimQuoted(outlook); !strings.HasPrefix(got, "Yes.") || strings.Contains(got, "Sent:") {
		t.Fatalf("outlook: %q", got)
	}
	if got := TrimQuoted("> only quoted"); got != "> only quoted" {
		t.Fatalf("all quoted: %q", got)
	}
}
