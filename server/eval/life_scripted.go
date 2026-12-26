package main

import (
	"regexp"
	"strings"

	"acorn/eval/life"
	"acorn/eval/month"
)

// scriptedLife answers the fake provider as one of the scripted assistants,
// which saves and forgets with the real memory tools. The score of such a life
// is known beforehand, so it tests the driver.
type scriptedLife struct{ life.Scripted }

var memID = regexp.MustCompile(`"id"\s*:\s*"([^"]+)"`)

// say answers a message, or uses the memory tools first. A message can hold
// older ones before it (a handover), so the last text that is known counts.
func (b scriptedLife) say(c chat) (string, []toolUse) {
	user, results := c.User, c.Results
	at := 0
	// The end counts, because the subject of a mail can be a word of a chat.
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
					calls = append(calls, toolUse{"memory_save", map[string]any{"content": f.Note(i)}})
				}
			}
		}
		if b.Kind != "hoarder" {
			for _, id := range step.Forget {
				calls = append(calls, toolUse{"memory_search", map[string]any{"query": id}})
			}
		}
	} else if len(step.Forget) > 0 && !strings.Contains(results, "Forgotten") {
		for _, chunk := range strings.Split(results, "{")[1:] {
			for _, id := range step.Forget {
				if m := memID.FindStringSubmatch(chunk); m != nil && strings.Contains(chunk, "("+id+")") {
					calls = append(calls, toolUse{"memory_forget", map[string]any{"id": m[1]}})
				}
			}
		}
	}
	if step.Kind == month.EventChat || len(calls) > 0 {
		return "Notiert.", calls
	}
	return Sentinel, nil
}
