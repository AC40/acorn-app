package memory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func TestWords(t *testing.T) {
	w := newWords([]string{"5093", "Expects a girl", "C++", "Zoë"})
	for in, want := range map[string]string{
		"The code is 5093.":             "The code is [forgotten].",
		"15093 and 50931 and x5093":     "15093 and 50931 and x5093",
		"5093,5093":                     "[forgotten],[forgotten]",
		"she EXPECTS  a\n girl in May":  "she [forgotten] in May",
		"I write C++ and Zoë, not Zoës": "I write [forgotten] and [forgotten], not Zoës",
		"nothing":                       "nothing",
	} {
		if got, ok := w.clean(in); got != want || ok != (in != want) {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	// A session file is JSON in lines; it must stay that.
	line := `{"a":"door\n5093","b":[1,"expects a\ngirl"]}`
	got, _ := w.clean(line)
	var v map[string]any
	if err := json.Unmarshal([]byte(got), &v); err != nil || w.has(got) {
		t.Fatalf("%v %s", err, got)
	}
	if raw, ok := w.json(json.RawMessage(`{"n":12345678901234567,"t":"5093"}`)); !ok || string(raw) != `{"n":12345678901234567,"t":"[forgotten]"}` {
		t.Fatal(string(raw))
	}
	if got, ok := newWords(nil).clean("x"); ok || got != "x" {
		t.Fatal("no words clean nothing")
	}
}

// A name and a phrase that starts with it are both forgotten, also where the
// phrase goes on as another word.
func TestEachWordIsLookedForAlone(t *testing.T) {
	w := newWords([]string{"Anna Berg", "Anna", "Berg 5"})
	for in, want := range map[string]string{
		"Anna Bergmann called": "[forgotten] Bergmann called",
		"Anna Berg called":     "[forgotten] called",
		"at Anna Berg 5, then": "at [forgotten], then",
		"Annabel, Anna":        "Annabel, [forgotten]",
	} {
		if got, _ := w.clean(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// JSON writes some letters in another way.
func TestWordsWithSignsInJSON(t *testing.T) {
	w := newWords([]string{"R&D budget", "Mia", `the "blue" room`, "Zoë"})
	for _, text := range []string{"the R&D budget is low", `in the "blue" room`, "for Ida&Mia"} {
		raw := domain.MustJSON(map[string]string{"t": text})
		if got, ok := w.json(raw); !ok || !strings.Contains(string(got), Gone) {
			t.Errorf("data: %s", got)
		}
		got, ok := w.clean(string(raw)) // a stored value that is cleaned as text
		if !ok || !json.Valid([]byte(got)) || !strings.Contains(got, Gone) {
			t.Errorf("text: %s", got)
		}
	}
	if got, ok := w.json(json.RawMessage(`{"t":"for Zo\u00eb"}`)); !ok || string(got) != `{"t":"for [forgotten]"}` {
		t.Errorf("%s", got)
	}
	same := json.RawMessage(`{"t":"nothing\n\u0026 more"}`)
	if got, ok := w.json(same); ok || string(got) != string(same) {
		t.Errorf("%s", got)
	}
	if got, ok := newWords([]string{"5093"}).json(json.RawMessage(`{"t":"5093\`)); !ok || got != nil {
		t.Errorf("%s", got)
	}
}

func TestHiddenKnowsTheTime(t *testing.T) {
	at := time.Now()
	h := hiddenOf([]store.Forgotten{{Words: []string{"5093"}, Items: []string{"m1"}, TurnID: "t1", At: at}})
	item := func(id, turn, text string, when time.Time) domain.Item {
		return domain.Item{ID: id, TurnID: &turn, Text: &text, CreatedAt: when}
	}
	for _, c := range []struct {
		it   domain.Item
		want string
	}{
		{item("a", "t0", "code 5093", at.Add(-time.Hour)), "code [forgotten]"},
		{item("b", "t1", "forgot 5093", at.Add(time.Second)), "forgot [forgotten]"}, // the turn that forgets
		{item("c", "t2", "new code 5093", at.Add(time.Hour)), "new code 5093"},      // said again
		{item("m1", "t0", "she knows", at.Add(-time.Hour)), goneMessage},
	} {
		if got := domain.Deref(h.Item(c.it).Text); got != c.want {
			t.Errorf("%s: %q", c.it.ID, got)
		}
	}
	if h.Text(at.Add(time.Hour), "5093") != "5093" || h.Text(time.Time{}, "5093") != Gone {
		t.Error("the time of a text")
	}
}

func TestWordsInNumbersAndKeys(t *testing.T) {
	got, ok := newWords([]string{"5093"}).json(json.RawMessage(`{"args":{"code":5093,"5093":[1,5093,15093]}}`))
	if want := `{"args":{"[forgotten]":[1,0,15093],"code":0}}`; !ok || string(got) != want {
		t.Fatal(string(got))
	}
}

// A phone number or a long code is the same one in another spelling; a short
// number and a longer one are not.
func TestWordsNumbersInOtherSpellings(t *testing.T) {
	w := newWords([]string{"0201 555 0142", "49.800"})
	for in, want := range map[string]string{
		"call 0201-5550142 or (0201) 555-0142": "call [forgotten] or ([forgotten]",
		"02015550142":                          "[forgotten]",
		"49,800 euros, 49800":                  "[forgotten] euros, [forgotten]",
		"149800 and 498001":                    "149800 and 498001",
		"0201 555 0143":                        "0201 555 0143",
	} {
		if got, _ := w.clean(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got, ok := newWords([]string{"5093"}).clean("50-93"); ok {
		t.Error(got)
	}
	if got, ok := newWords([]string{"+49 201 555 0142"}).clean("+492015550142"); !ok || got != "+[forgotten]" {
		t.Error(got)
	}
}
