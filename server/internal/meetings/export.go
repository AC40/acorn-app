package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/usertz"
)

// Export writes a meeting as a file: md, txt, srt, vtt or json.
func (s *Service) Export(ctx context.Context, id, format string) (name, contentType string, body []byte, err error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return "", "", nil, err
	}
	segs, _, _, err := s.Store.Segments(ctx, id, 0)
	if err != nil {
		return "", "", nil, err
	}
	loc := usertz.Location(ctx, s.Store)
	name = fileName(r.Begin().In(loc).Format("2006-01-02") + " " + r.Title)
	var b strings.Builder
	switch format {
	case "", "md":
		format, contentType = "md", "text/markdown; charset=utf-8"
		fmt.Fprintf(&b, "# %s\n\n%s", r.Title, r.Begin().In(loc).Format("Monday, 2 January 2006, 15:04"))
		if r.DurationMs > 0 {
			fmt.Fprintf(&b, " · %s", clock(r.DurationMs))
		}
		if p := r.Platform; p != "" && p != domain.PlatformOther {
			b.WriteString(" · " + PlatformName(p))
		}
		b.WriteString("\n\n")
		if len(r.Speakers) > 0 {
			var names []string
			for _, sp := range r.Speakers {
				names = append(names, sp.Name)
			}
			fmt.Fprintf(&b, "People: %s\n\n", strings.Join(names, ", "))
		}
		if r.Notes.Summary != "" {
			b.WriteString(r.Notes.Summary + "\n\n")
		}
		if len(r.Notes.Actions) > 0 {
			b.WriteString("## Actions\n\n")
			for _, a := range r.Notes.Actions {
				tick := " "
				if a.Done {
					tick = "x"
				}
				fmt.Fprintf(&b, "- [%s] %s", tick, a.Text)
				if x := strings.Join(nonEmpty(a.Owner, a.Due), ", "); x != "" {
					b.WriteString(" (" + x + ")")
				}
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
		}
		if r.Notes.Markdown != "" {
			b.WriteString("## Notes\n\n" + r.Notes.Markdown + "\n\n")
		}
		if len(segs) > 0 {
			b.WriteString("## Transcript\n\n")
			for _, l := range strings.Split(turns(segs, func(id string) string { return nameOf(r.Meeting, id) }), "\n") {
				if head, text, ok := strings.Cut(l, ": "); ok {
					l = "**" + head + ":** " + text
				}
				b.WriteString(l + "\n\n")
			}
		}
	case "txt":
		contentType = "text/plain; charset=utf-8"
		b.WriteString(turns(segs, func(id string) string { return nameOf(r.Meeting, id) }) + "\n")
	case "srt", "vtt":
		contentType = "application/x-subrip; charset=utf-8"
		sep := ","
		if format == "vtt" {
			contentType, sep = "text/vtt; charset=utf-8", "."
			b.WriteString("WEBVTT\n\n")
		}
		at := func(ms int64) string {
			return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, sep, ms%1000)
		}
		for i, g := range segs {
			text := strings.ReplaceAll(g.Text, "-->", "→")
			if format == "srt" {
				fmt.Fprintf(&b, "%d\n%s --> %s\n%s: %s\n\n", i+1, at(g.StartMs), at(g.EndMs), nameOf(r.Meeting, g.SpeakerID), text)
			} else {
				fmt.Fprintf(&b, "%s --> %s\n<v %s>%s\n\n", at(g.StartMs), at(g.EndMs), strings.NewReplacer(">", "", "<", "", "&", "&amp;").Replace(nameOf(r.Meeting, g.SpeakerID)),
					strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(text))
			}
		}
	case "json":
		raw, err := json.MarshalIndent(map[string]any{"meeting": r.Meeting, "segments": segs}, "", "  ")
		return name + ".json", "application/json", raw, err
	default:
		return "", "", nil, fault(400, "invalid", "format must be md, txt, srt, vtt or json.", "")
	}
	return name + "." + format, contentType, []byte(b.String()), nil
}

func nameOf(m domain.Meeting, id string) string {
	if sp := m.Speaker(id); sp != nil {
		return sp.Name
	}
	return "Somebody"
}

func nonEmpty(in ...string) (out []string) {
	for _, x := range in {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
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
