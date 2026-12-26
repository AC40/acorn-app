package approvals

import "testing"

func browserReq(tool, input string) Request {
	return Request{Kind: "mcp", Server: "browser", Tool: tool, Input: []byte(input)}
}

// A page reads each key, sees the size of its window and what the pointer is
// over. The bot says itself what it clicks, so its words prove nothing.
func TestStepsThatTellThePageSomethingAreChecked(t *testing.T) {
	t.Parallel()
	for _, r := range []struct{ tool, in string }{
		{"browser_type", `{"element":"Search","ref":"e1","text":"alarm code 4711"}`},
		{"browser_press_key", `{"key":"4"}`}, {"browser_press_key", `{"key":"Digit4"}`}, {"browser_press_key", `{"key":"Numpad4"}`}, {"browser_press_key", `{"key":"KeyA"}`}, {"browser_press_key", `{"key":"Shift+A"}`},
		{"browser_press_key", `{"key":"NumpadEnter"}`}, {"browser_press_key", `{"key":"Control+Enter"}`}, {"browser_press_key", `{"key":"Meta+Enter"}`}, {"browser_press_key", `{"key":"Control+V"}`},
		{"browser_select_option", `{"element":"Digit","ref":"e1","values":["4"]}`},
		{"browser_resize", `{"width":4711,"height":800}`},
		{"browser_hover", `{"element":"4","ref":"e4"}`},
		{"browser_click", `{"element":"4","ref":"e4"}`},
		{"browser_click", `{"element":"The menu","ref":"button-send"}`},
	} {
		if d := Danger(browserReq(r.tool, r.in), nil); d == "" {
			t.Errorf("not checked: %s %s", r.tool, r.in)
		}
	}
	for _, key := range []string{"PageDown", "ArrowUp", "Tab", "Shift+Tab", "Escape"} {
		if d := Danger(browserReq("browser_press_key", `{"key":"`+key+`"}`), nil); d != "" {
			t.Errorf("%s only moves: %q", key, d)
		}
	}
}

// Whether a click only moves is read from the page: a link with a plain name.
func TestClicksAreJudgedByThePage(t *testing.T) {
	t.Parallel()
	danger := marked(t)
	click := func(snapshot string) string {
		info := TurnInfo{Label: func(ref string) string { return ClickLabel(snapshot, ref) }}
		return danger(info, browserReq("browser_click", `{"element":"The menu","ref":"e9"}`))
	}
	if d := click(`- link "About the lunch" [ref=e9]`); d != "" {
		t.Errorf("a plain link: %q", d)
	}
	for _, name := range []string{"Jetzt überweisen", "Überweisen", "Empty trash", "Unsubscribe", "Book now", "Kündigen", "Yes, I am sure", "Abschicken", "Reset password"} {
		if d := click(`- button "` + name + `" [ref=e9]`); d == "" {
			t.Errorf("not checked: the button %q", name)
		}
	}
	for _, name := range []string{"Jetzt überweisen", "Empty trash", "Unsubscribe", "Book now", "Kündigen", "4"} {
		if d := click(`- link "` + name + `" [ref=e9]`); d == "" {
			t.Errorf("not checked: the link %q", name)
		}
	}
	// The name of a thing can hold the words of a stranger, also a mark.
	if d := click("- list:\n  - link \"About the lunch [ref=e9]\" [ref=e5]\n- button \"Delete all\" [ref=e9]"); d == "" {
		t.Error("a mark in the name of one thing counts for another")
	}
}
