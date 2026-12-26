package domain

import "testing"

// The texts are in the databases and the bot tokens of released servers.
func TestSessionText(t *testing.T) {
	for text, s := range map[string]Session{
		"01BOT":              ChatSession("01BOT"),
		"01BOT@01GROUP":      GroupSession("01BOT", "01GROUP"),
		"01BOT#01TASK":       TaskSession("01BOT", "01TASK"),
		"01BOT@routine:01R":  RoutineSession("01BOT", "01R"),
		"01BOT@side:01S":     SideSession("01BOT", "01S"),
		"01BOT@side:front-2": FrontSession("01BOT", 2),
		"routine:01R":        PromptSession("01R"),
		"before:01BOT":       BeforeFresh("01BOT"),
	} {
		if s.String() != text {
			t.Errorf("%+v is written %q, want %q", s, s, text)
		}
		if got := ParseSession(text); got != s {
			t.Errorf("%q is read as %+v, want %+v", text, got, s)
		}
	}
	if s := GroupSession("b", ""); s != ChatSession("b") {
		t.Errorf("no group: %+v", s)
	}
}

func TestSessionID(t *testing.T) {
	ids := func(s Session) [4]string { return [4]string{s.GroupID(), s.TaskID(), s.RoutineID(), s.SideID()} }
	for s, want := range map[Session][4]string{
		ChatSession("b"):         {},
		GroupSession("b", "x"):   {"x", "", "", ""},
		TaskSession("b", "x"):    {"", "x", "", ""},
		RoutineSession("b", "x"): {"", "", "x", ""},
		SideSession("b", "x"):    {"", "", "", "x"},
		FrontSession("b", 1):     {},
	} {
		if got := ids(s); got != want {
			t.Errorf("%s: %q, want %q", s, got, want)
		}
	}
}
