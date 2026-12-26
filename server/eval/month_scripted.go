package main

import (
	"slices"
	"strings"

	"acorn/eval/month"
)

// scriptedMonth answers the fake provider as one of the scripted assistants.
// The score of such a month is known beforehand, so it tests the driver.
type scriptedMonth struct {
	month.Scripted
	r *monthRun
}

// say finds what a message is about, and answers as the scripted assistant.
func (b scriptedMonth) say(c chat) (string, []toolUse) {
	msg, now := c.User, b.r.clock.Now()
	var hit *month.Event
	var notices []string
	for i := range b.S.Events {
		e := &b.S.Events[i]
		if e.At.After(now) {
			break
		}
		switch e.Kind {
		case month.EventChat, month.EventAsk:
			if strings.Contains(msg, strings.TrimSpace(e.Text)) {
				hit = e
			}
		case month.EventMail:
			first, _, _ := strings.Cut(e.Text, "\n")
			if strings.Contains(msg, "New mail") && strings.Contains(msg, e.Subject) && strings.Contains(msg, strings.TrimSuffix(oneLine(first, 60), "…")) {
				if n := b.Notice(e); n != "" {
					notices = append(notices, n)
				}
			}
		}
	}
	switch {
	case slices.ContainsFunc(b.r.P.Brief, func(name string) bool { return strings.Contains(msg, name) }):
		if t := b.Brief(now.In(b.r.zone)); t != "" {
			return t, nil
		}
	case hit != nil:
		return b.Answer(hit), nil
	case len(notices) > 0:
		return strings.Join(notices, "\n"), nil
	}
	return Sentinel, nil
}
