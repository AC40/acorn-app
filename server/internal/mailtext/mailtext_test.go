package mailtext

import (
	"strings"
	"testing"
)

func TestWholeKeepsQuotes(t *testing.T) {
	h := `<style>x{}</style><p>Yes, <a href="https://a.test/x">here</a>.</p><div>On Monday Anna wrote:</div><blockquote type=cite><p>Is it done?</p><blockquote>old</blockquote></blockquote><p>Bye</p>`
	want := "Yes, here (https://a.test/x).\n\nOn Monday Anna wrote:\n\n>\n> Is it done?\n>\n> > old\n>\n\nBye"
	if got := Whole(h); got != want {
		t.Fatalf("%q", got)
	}
	if got := FromHTML(h); got != "Yes, here (https://a.test/x)." {
		t.Fatalf("%q", got)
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
