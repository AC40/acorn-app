package meetings

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/usertz"
)

// Export writes a meeting as a file: md, txt, srt, vtt or json.
func (s *Service) Export(ctx context.Context, id, format string) (name, contentType string, body []byte, err error) {
	format = cmp.Or(format, "md")
	write, ok := exports[format]
	if !ok {
		return "", "", nil, httpx.Invalid("format must be md, txt, srt, vtt or json.", "")
	}
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return "", "", nil, err
	}
	segs, _, _, err := s.Store.Segments(ctx, id, 0)
	if err != nil {
		return "", "", nil, err
	}
	at := r.Begin().In(usertz.Location(ctx, s.Store))
	return fileName(at.Format(time.DateOnly)+" "+r.Title) + "." + format, write.contentType, []byte(write.fn(r.Meeting, segs, at)), nil
}

// exports are the formats of a file. at is when the meeting began, where the
// user lives.
var exports = map[string]struct {
	contentType string
	fn          func(m domain.Meeting, segs []domain.MeetingSegment, at time.Time) string
}{
	"md":   {"text/markdown; charset=utf-8", asMarkdown},
	"txt":  {"text/plain; charset=utf-8", asText},
	"srt":  {"application/x-subrip; charset=utf-8", asSRT},
	"vtt":  {"text/vtt; charset=utf-8", asVTT},
	"json": {"application/json", asJSON},
}

func asMarkdown(m domain.Meeting, segs []domain.MeetingSegment, at time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s", m.Title, at.Format("Monday, 2 January 2006, 15:04"))
	if m.DurationMs > 0 {
		fmt.Fprintf(&b, " · %s", clock(m.DurationMs))
	}
	if p := m.Platform; p != "" && p != domain.PlatformOther {
		b.WriteString(" · " + PlatformName(p))
	}
	b.WriteString("\n\n")
	if len(m.Speakers) > 0 {
		var names []string
		for _, sp := range m.Speakers {
			names = append(names, sp.Name)
		}
		fmt.Fprintf(&b, "People: %s\n\n", strings.Join(names, ", "))
	}
	if m.Notes.Summary != "" {
		b.WriteString(m.Notes.Summary + "\n\n")
	}
	if len(m.Notes.Actions) > 0 {
		b.WriteString("## Actions\n\n")
		for _, a := range m.Notes.Actions {
			fmt.Fprintf(&b, "- [%s] %s", tick(a), a.Text)
			if x := strings.Join(slices.DeleteFunc([]string{a.Owner, a.Due}, func(x string) bool { return x == "" }), ", "); x != "" {
				b.WriteString(" (" + x + ")")
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	if m.Notes.Markdown != "" {
		b.WriteString("## Notes\n\n" + m.Notes.Markdown + "\n\n")
	}
	if len(segs) > 0 {
		b.WriteString("## Transcript\n\n")
		for _, t := range turnsOf(segs, nameIn(m)) {
			fmt.Fprintf(&b, "**[%s] %s:** %s\n\n", clock(t.AtMs), t.Speaker, t.Text)
		}
	}
	return b.String()
}

func tick(a domain.MeetingAction) string {
	if a.Done {
		return "x"
	}
	return " "
}

func asText(m domain.Meeting, segs []domain.MeetingSegment, _ time.Time) string {
	return plainTurns(turnsOf(segs, nameIn(m))) + "\n"
}

func subtitleTime(ms int64, dot string) string {
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, dot, ms%1000)
}

func asSRT(m domain.Meeting, segs []domain.MeetingSegment, _ time.Time) string {
	var b strings.Builder
	name := nameIn(m)
	for i, g := range segs {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s: %s\n\n", i+1, subtitleTime(g.StartMs, ","), subtitleTime(g.EndMs, ","), name(g.SpeakerID), strings.ReplaceAll(g.Text, "-->", "→"))
	}
	return b.String()
}

func asVTT(m domain.Meeting, segs []domain.MeetingSegment, _ time.Time) string {
	inTag := strings.NewReplacer(">", "", "<", "", "&", "&amp;")
	inText := strings.NewReplacer("-->", "→", "&", "&amp;", "<", "&lt;")
	b := strings.Builder{}
	b.WriteString("WEBVTT\n\n")
	name := nameIn(m)
	for _, g := range segs {
		fmt.Fprintf(&b, "%s --> %s\n<v %s>%s\n\n", subtitleTime(g.StartMs, "."), subtitleTime(g.EndMs, "."), inTag.Replace(name(g.SpeakerID)), inText.Replace(g.Text))
	}
	return b.String()
}

func asJSON(m domain.Meeting, segs []domain.MeetingSegment, _ time.Time) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{"meeting": m, "segments": segs})
	return b.String()
}

// nameIn gives the names of a meeting's speakers as they stand there.
func nameIn(m domain.Meeting) func(speakerID string) string {
	return func(id string) string {
		if sp := m.Speaker(id); sp != nil {
			return sp.Name
		}
		return "Somebody"
	}
}

func fileName(t string) string {
	t = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, t)
	return strings.Trim(domain.Truncate(oneLine(t), 120), " .…")
}
