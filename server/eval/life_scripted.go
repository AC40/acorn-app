package main

import (
	"fmt"
	"strings"

	"acorn/eval/life"
	"acorn/eval/month"
)

type scriptedLife struct{ life.Scripted }

func (b scriptedLife) say(c chat) (string, []toolUse) {
	user, results := c.User, c.Results
	at := 0
	end := func(text string) int {
		if i := strings.LastIndex(user, text); i >= 0 {
			return i + len(text)
		}
		return 0
	}
	var ask *life.Ask
	var step *life.Step
	for _, a := range b.S.Asks {
		if i := end(a.Text); i > at {
			at, ask = i, a
		}
	}
	for _, p := range b.S.Parts {
		for _, st := range p.Steps {
			for _, e := range st.Events {
				text := e.Text
				switch e.Kind {
				case month.EventMail:
					text = "New mail: " + e.Subject + "\n"
				case month.EventNew:
					text = e.Appt.Title
				}
				if i := end(text); i > at {
					at, ask, step = i, nil, st
				}
			}
		}
	}
	if ask != nil {
		return b.Answer(ask), nil
	}
	if step == nil {
		return Sentinel, nil
	}
	var calls []toolUse
	if results == "" {
		for _, f := range b.S.Facts {
			for i, v := range f.Values {
				if v.Step == step {
					calls = append(calls, toolUse{"memory", map[string]any{"command": "create",
						"path": fmt.Sprintf("/memories/%s-%d.md", f.ID, i+1), "file_text": "# Notiz\n\n- " + f.Note(i) + "\n"}})
				}
			}
		}
	}
	if step.Kind == month.EventChat || len(calls) > 0 {
		return "Notiert.", calls
	}
	return Sentinel, nil
}
