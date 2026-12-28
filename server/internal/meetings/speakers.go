package meetings

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func kindOf(sp domain.MeetingSpeaker) string {
	switch {
	case sp.Kind != "":
		return sp.Kind
	case strings.HasPrefix(sp.Label, "speaker_"):
		return domain.SpeakerVoice
	case sp.Label == "me":
		return domain.SpeakerMe
	case sp.Label == "others":
		return domain.SpeakerOthers
	}
	return domain.SpeakerPerson
}

func speakerFor(r *store.MeetingRecord, kind, label string, me []string) *domain.MeetingSpeaker {
	if sp := r.Speaker(r.Work.Merged[mergeKey(kind, label)]); sp != nil {
		return sp
	}
	for i := range r.Speakers {
		if sp := &r.Speakers[i]; sp.Label == label && kindOf(*sp) == kind {
			return sp
		}
	}
	name := cleanName(label)
	switch kind {
	case domain.SpeakerMe:
		name = "Me"
	case domain.SpeakerOthers:
		name = "Others"
		if r.Source == domain.MeetingRoom {
			name = "Speaker"
		}
	case domain.SpeakerVoice:
		name = freeName(r.Meeting)
	}
	n := len(r.Speakers) + 1
	for r.Speaker(fmt.Sprintf("s%d", n)) != nil {
		n++
	}
	r.Speakers = append(r.Speakers, domain.MeetingSpeaker{ID: fmt.Sprintf("s%d", n), Name: cmp.Or(name, "Somebody"), Label: label, Kind: kind,
		IsMe: kind == domain.SpeakerMe || kind == domain.SpeakerPerson && slices.Contains(me, strings.ToLower(name))})
	return &r.Speakers[len(r.Speakers)-1]
}

func freeName(m domain.Meeting) string {
	n := 1
	for _, sp := range m.Speakers {
		if kindOf(sp) == domain.SpeakerVoice {
			n++
		}
	}
	for slices.ContainsFunc(m.Speakers, func(sp domain.MeetingSpeaker) bool { return sp.Name == fmt.Sprintf("Speaker %d", n) }) {
		n++
	}
	return fmt.Sprintf("Speaker %d", n)
}

func mergeKey(kind, label string) string { return kind + ":" + label }

func merge(r *store.MeetingRecord, from, into string) {
	sp := *r.Speaker(from)
	if r.Work.Merged == nil {
		r.Work.Merged = map[string]string{}
	}
	for k, id := range r.Work.Merged {
		if id == from {
			r.Work.Merged[k] = into
		}
	}
	if kind := kindOf(sp); kind != domain.SpeakerVoice {
		r.Work.Merged[mergeKey(kind, sp.Label)] = into
	}
	r.Speakers = slices.DeleteFunc(r.Speakers, func(x domain.MeetingSpeaker) bool { return x.ID == from })
}

func dropSpeakers(r *store.MeetingRecord, segs []domain.MeetingSegment) {
	has := map[string]bool{}
	for _, g := range segs {
		has[g.SpeakerID] = true
	}
	r.Speakers = slices.DeleteFunc(r.Speakers, func(sp domain.MeetingSpeaker) bool {
		return !has[sp.ID] && kindOf(sp) != domain.SpeakerPerson
	})
}

func cleanName(n string) string { return domain.Truncate(oneLine(n), 80) }

var numbered = regexp.MustCompile(`^Speaker \d+$`)

func unnamed(sp domain.MeetingSpeaker) bool {
	return !sp.Named && (kindOf(sp) != domain.SpeakerPerson || numbered.MatchString(sp.Name))
}

func speakerName(m domain.Meeting, id string) string {
	sp := m.Speaker(id)
	switch {
	case sp == nil:
		return "Somebody"
	case sp.IsMe && sp.Name == "Me":
		return "The user"
	}
	return sp.Name
}

func nameSpeaker(r *store.MeetingRecord, sp *domain.MeetingSpeaker, name string) {
	old := sp.Name
	sp.Name, sp.Named = name, true
	renameIn(&r.Notes, old, name)
}

func renameIn(n *domain.MeetingNotes, old, name string) {
	if n.Edited {
		return
	}
	for i := range n.Actions {
		if strings.EqualFold(n.Actions[i].Owner, old) {
			n.Actions[i].Owner = name
		}
	}
	if !numbered.MatchString(old) {
		return
	}
	swap := func(t *string) { *t = replaceWhole(*t, old, name) }
	swap(&n.Summary)
	swap(&n.Markdown)
	for i := range n.Actions {
		swap(&n.Actions[i].Text)
		swap(&n.Actions[i].Owner)
	}
}

func replaceWhole(t, old, name string) string {
	var b strings.Builder
	for {
		i := strings.Index(t, old)
		if i < 0 {
			return b.String() + t
		}
		end := i + len(old)
		b.WriteString(t[:i])
		if end < len(t) && t[end] >= '0' && t[end] <= '9' {
			b.WriteString(old)
		} else {
			b.WriteString(name)
		}
		t = t[end:]
	}
}

func markMine(m *domain.Meeting) {
	me := ""
	for _, sp := range m.Speakers {
		if sp.IsMe {
			me = sp.Name
			break
		}
	}
	for i := range m.Notes.Actions {
		a := &m.Notes.Actions[i]
		switch o := strings.ToLower(strings.TrimSpace(a.Owner)); {
		case slices.Contains([]string{"the user", "me", "you", "user"}, o):
			a.Owner, a.Mine = cmp.Or(me, "Me"), true
		default:
			a.Mine = me != "" && o == strings.ToLower(me)
		}
	}
}
