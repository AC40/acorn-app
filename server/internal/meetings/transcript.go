package meetings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/meetings/attendee"
	"acorn/internal/store"
	"acorn/internal/voice"
)

// Transcribe makes a new transcript from the audio.
func (s *Service) Transcribe(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	if r.Audio == nil {
		return r.Meeting, httpx.Err(409, "no_audio", "There is no audio for this meeting.", "")
	}
	if !domain.MeetingEnded(r.State) {
		return r.Meeting, httpx.Err(409, "still_running", "This meeting is not over yet.", "Wait until it is.")
	}
	fromCal := r.Source == domain.MeetingCal && r.Transcript.Segments == 0 // Cal.com may have one
	if !fromCal && !s.Speech.Ready(ctx) {
		return r.Meeting, httpx.Err(409, "voice_needs_key", "Writing audio down needs an ElevenLabs key.", "Add it in Settings › Voice.")
	}
	if r.Transcript.State == domain.PartWorking {
		return r.Meeting, nil
	}
	r, err = s.change(ctx, id, func(r *store.MeetingRecord) error {
		r.Transcript.State, r.Transcript.Problem = domain.PartWorking, nil
		return nil
	})
	if err != nil {
		return r.Meeting, err
	}
	s.spawn(func(ctx context.Context) {
		s.transcript(ctx, id, true)
		if r, err := s.Store.Meeting(ctx, id); err == nil && r.Notes.State == domain.PartNone && r.Transcript.Segments > 0 && s.Settings(ctx).WriteNotes {
			_, _ = s.WriteNotes(ctx, id, r.Work.NotesWish, "")
		}
	})
	return r.Meeting, nil
}

// transcript writes the audio down with ElevenLabs when that is better than
// what there is: always for recordings, and for calls when their captions
// were used, when lines were lost, or when the user asks (again).
func (s *Service) transcript(ctx context.Context, id string, again bool) {
	r, err := s.again(ctx, func() (store.MeetingRecord, error) { return s.Store.Meeting(ctx, id) })
	if err != nil || r.Audio == nil {
		return
	}
	if r.Source == domain.MeetingBot && !r.Work.Captions && r.Work.Refused == 0 && !again {
		return
	}
	fail := func(p *domain.Problem) {
		_, _ = s.insist(ctx, id, func(r *store.MeetingRecord) error {
			r.Transcript.State, r.Transcript.Problem = domain.PartFailed, p
			if r.Transcript.Segments > 0 { // the older lines stay
				r.Transcript.State = domain.PartFinal
			}
			return nil
		})
	}
	if !s.Speech.Ready(ctx) {
		if r.Source == domain.MeetingCal && r.Transcript.Segments == 0 {
			found, err := s.calTranscript(ctx, r)
			if err != nil && ctx.Err() == nil {
				s.Log.Warn("meetings: the transcript of Cal.com", "meeting", id, "err", err)
				fail(problem("cal_transcript", "The transcript could not be fetched from Cal.com.", "Try again, or add an ElevenLabs key in Settings › Voice.", true))
			}
			if err != nil || found {
				return
			}
		}
		if r.Transcript.Segments > 0 {
			_, _ = s.insist(ctx, id, func(r *store.MeetingRecord) error {
				r.Transcript.State, r.Transcript.Problem, r.Work.Refused = domain.PartFinal, nil, 0
				return nil
			})
			return
		}
		fail(problem("voice_needs_key", "Writing audio down needs an ElevenLabs key.", "Add it in Settings › Voice, then try again.", true))
		return
	}
	h, err := s.listen(ctx, r)
	if ctx.Err() != nil {
		return // goes on after the restart
	}
	if err != nil {
		s.Log.Warn("meetings: transcript", "meeting", id, "err", err)
		fail(problemOf(err, "transcript_failed", "The audio could not be written down."))
		return
	}
	_, _ = s.again(ctx, func() (store.MeetingRecord, error) {
		return s.writeLines(ctx, id, true, func(r *store.MeetingRecord) ([]domain.MeetingSegment, error) {
			old, _, _, err := s.Store.Segments(ctx, id, 0)
			if err != nil {
				return nil, err
			}
			segs := h.lines(r, old)
			r.Transcript.State, r.Transcript.Source, r.Transcript.Problem, r.Work.Refused = domain.PartFinal, domain.TranscriptScribe, nil, 0
			r.Transcript.Language = cmp.Or(language2(h.language), r.Transcript.Language)
			return segs, nil
		})
	})
}

// heard is what ElevenLabs made of the parts of a recording: of the one mix,
// or of the user and the others apart.
type heard struct {
	apart             bool
	mix, mine, theirs voice.ScribeResult
	language          string
}

// listen asks ElevenLabs. It takes minutes for a long call.
func (s *Service) listen(ctx context.Context, r store.MeetingRecord) (h heard, err error) {
	names := slices.Clone(r.Work.People)
	for _, sp := range r.Speakers {
		if sp.Named || r.Source == domain.MeetingBot {
			names = append(names, sp.Name)
		}
	}
	names = append(names, r.Title)
	language := s.Settings(ctx).Language
	ask := func(part string, diarize bool) (voice.ScribeResult, error) {
		f, err := os.Open(s.PartPath(r.ID, part, r.Work.Parts[part].ContentType))
		if err != nil {
			return voice.ScribeResult{}, err
		}
		defer f.Close()
		return s.Speech.Write(ctx, voice.ScribeRequest{Name: filepath.Base(f.Name()), Audio: f, Diarize: diarize, Language: language, Names: names})
	}
	_, me := r.Work.Parts[PartMe]
	_, others := r.Work.Parts[PartOthers]
	if h.apart = me && others; !h.apart {
		h.mix, err = ask(PartMix, true)
		h.language = h.mix.Language
		return h, err
	}
	done := make(chan error, 1)
	go func() {
		var err error
		h.mine, err = ask(PartMe, false)
		done <- err
	}()
	h.theirs, err = ask(PartOthers, true)
	err = errors.Join(err, <-done)
	h.language = cmp.Or(h.theirs.Language, h.mine.Language)
	return h, err
}

// lines makes the lines and finds out who speaks. old are the lines so far.
func (h heard) lines(r *store.MeetingRecord, old []domain.MeetingSegment) []domain.MeetingSegment {
	voiceOf := func(v string) string { return speakerFor(r, domain.SpeakerVoice, cmp.Or(v, "speaker_0"), nil).ID }
	var segs []domain.MeetingSegment
	if h.apart {
		me := speakerFor(r, domain.SpeakerMe, "me", nil).ID
		segs = scribeLines("o", h.theirs, voiceOf)
		segs = append(segs, dropEcho(scribeLines("m", h.mine, func(string) string { return me }), segs)...)
	} else {
		// The call knew who spoke when; ElevenLabs only knows the voices.
		known := map[string]string{}
		if r.Source == domain.MeetingBot || r.Transcript.Source == domain.TranscriptScribe {
			known = matchVoices(scribeLines("x", h.mix, func(v string) string { return v }), old)
		}
		segs = scribeLines("x", h.mix, func(v string) string {
			if id := known[v]; id != "" {
				return id
			}
			return voiceOf(v)
		})
	}
	segs = keepEdited(segs, old)
	dropSpeakers(r, segs)
	return segs
}

// keepEdited puts the lines that the user has corrected into a new transcript,
// in place of the new lines at the same time.
func keepEdited(segs, old []domain.MeetingSegment) []domain.MeetingSegment {
	for _, e := range old {
		if !e.Edited {
			continue
		}
		segs = slices.DeleteFunc(segs, func(g domain.MeetingSegment) bool {
			both := overlap(g, e)
			// A longer line that says more than the corrected one stays.
			return g.Key == e.Key || both > 0 && both*2 >= g.EndMs-g.StartMs
		})
		segs = append(segs, e)
	}
	slices.SortStableFunc(segs, func(a, b domain.MeetingSegment) int { return cmp.Compare(a.StartMs, b.StartMs) })
	return segs
}

// scribeLines cuts a result into lines: a new one for each speaker, after a
// pause, and after a sentence when the line is long.
func scribeLines(prefix string, res voice.ScribeResult, id func(speaker string) string) []domain.MeetingSegment {
	const pause = 1600 // ms
	var out []domain.MeetingSegment
	var words []span
	speaker := ""
	flush := func() {
		if len(words) == 0 {
			return
		}
		for _, p := range cutWords(words) {
			out = append(out, domain.MeetingSegment{Key: fmt.Sprintf("%s%d", prefix, p.start), SpeakerID: id(speaker), StartMs: p.start, EndMs: p.end, Text: p.text, Final: true})
		}
		words = nil
	}
	for _, w := range res.Words {
		if w.Type != "" && w.Type != "word" {
			continue
		}
		t := span{w.Text, int64(w.Start * 1000), int64(w.End * 1000)}
		if len(words) > 0 && (w.Speaker != speaker || t.start-words[len(words)-1].end > pause) {
			flush()
		}
		speaker = w.Speaker
		words = append(words, t)
	}
	flush()
	// Two lines can start in the same millisecond.
	seen := map[string]int{}
	for i := range out {
		k := out[i].Key
		if n := seen[k]; n > 0 {
			out[i].Key = fmt.Sprintf("%s-%d", k, n)
		}
		seen[k]++
	}
	return out
}

func overlap(a, b domain.MeetingSegment) int64 {
	return max(0, min(a.EndMs, b.EndMs)-max(a.StartMs, b.StartMs))
}

// matchVoices finds for each voice the speaker who, by the older lines,
// spoke at the same times. A voice that fits nobody well is left out.
func matchVoices(voices, old []domain.MeetingSegment) map[string]string {
	shared, total := map[string]map[string]int64{}, map[string]int64{}
	first := 0
	for _, v := range voices {
		total[v.SpeakerID] += v.EndMs - v.StartMs
		for first < len(old) && old[first].EndMs < v.StartMs-60_000 {
			first++
		}
		for _, o := range old[first:] {
			if o.StartMs > v.EndMs {
				break
			}
			if d := overlap(v, o); d > 0 {
				if shared[v.SpeakerID] == nil {
					shared[v.SpeakerID] = map[string]int64{}
				}
				shared[v.SpeakerID][o.SpeakerID] += d
			}
		}
	}
	out := map[string]string{}
	for v, who := range shared {
		best, most := "", int64(0)
		for id, d := range who {
			if d > most || d == most && id < best {
				best, most = id, d
			}
		}
		if most*3 >= total[v] {
			out[v] = best
		}
	}
	return out
}

// dropEcho takes the lines out of "me" that are the others, heard again by
// the microphone from the loudspeakers: the same words at the same time.
func dropEcho(mine, theirs []domain.MeetingSegment) []domain.MeetingSegment {
	var out []domain.MeetingSegment
	for _, g := range mine {
		w := wordSet(g.Text)
		around := map[string]int{}
		for _, o := range theirs {
			if o.EndMs+1500 < g.StartMs || o.StartMs-1500 > g.EndMs {
				continue
			}
			for k, n := range wordSet(o.Text) {
				around[k] += n
			}
		}
		same, all := 0, 0
		for k, n := range w {
			all += n
			same += min(n, around[k])
		}
		// A short "yes" can be said by both; a sentence is not.
		if all >= 3 && same*100 >= all*70 {
			continue
		}
		out = append(out, g)
	}
	return out
}

func wordSet(t string) map[string]int {
	out := map[string]int{}
	for _, w := range strings.FieldsFunc(strings.ToLower(t), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
	}) {
		out[w]++
	}
	return out
}

const lineLength = 320

// captionLag is how long after the first word a caption shows (measured in a
// Teams call: 1.4 to 2 s). A jump to a line must not miss its beginning.
const captionLag = 1500

// utteranceLines turns utterances into lines of a meeting. A long one is cut
// at the end of a sentence, so that the reader can jump into it.
func utteranceLines(r *store.MeetingRecord, us []attendee.Utterance, me []string) []domain.MeetingSegment {
	zeroMs := r.Work.ZeroMs
	if r.Work.Captions {
		zeroMs += captionLag
	}
	var out []domain.MeetingSegment
	for _, u := range us {
		speaker := speakerFor(r, domain.SpeakerPerson, u.SpeakerName, me).ID
		if u.Transcription == nil {
			continue
		}
		text := strings.TrimSpace(u.Transcription.Transcript)
		if text == "" {
			continue
		}
		key := fmt.Sprintf("%s:%d", u.SpeakerUUID, u.TimestampMs)
		start := max(0, u.TimestampMs-zeroMs)
		g := domain.MeetingSegment{Key: key, SpeakerID: speaker, StartMs: start, EndMs: start + max(u.DurationMs, 200), Text: text, Final: true}
		w := u.Transcription.Words
		if len(text) <= lineLength || len(w) < 8 {
			out = append(out, g)
			continue
		}
		var words []span
		for _, x := range w {
			words = append(words, span{x.Word, start + int64(x.Start*1000), start + int64(x.End*1000)})
		}
		for i, p := range cutWords(words) {
			g.Key = fmt.Sprintf("%s:%d", key, i)
			if i == 0 {
				g.Key = key
			}
			g.Text, g.StartMs, g.EndMs = p.text, p.start, p.end
			out = append(out, g)
		}
	}
	return out
}

// span is a word or a line with its time.
type span struct {
	text       string
	start, end int64
}

// cutWords joins words to lines that end with a sentence.
func cutWords(words []span) []span {
	var out []span
	var b strings.Builder
	var p span
	flush := func() {
		if t := strings.TrimSpace(b.String()); t != "" {
			p.text = t
			out = append(out, p)
		}
		b.Reset()
		p = span{}
	}
	for _, w := range words {
		t := strings.TrimSpace(w.text)
		if t == "" {
			continue
		}
		if b.Len() == 0 {
			p.start = w.start
		} else {
			b.WriteByte(' ')
		}
		b.WriteString(t)
		p.end = w.end
		if n := b.Len(); n > lineLength/2 && strings.ContainsAny(t[len(t)-1:], ".?!") || n > 2*lineLength {
			flush()
		}
	}
	flush()
	return out
}

// turn is what one speaker said without a break by another one.
type turn struct {
	AtMs          int64
	Speaker, Text string
}

func (t turn) String() string { return fmt.Sprintf("[%s] %s: %s", clock(t.AtMs), t.Speaker, t.Text) }

// turnsOf joins lines to the paragraphs that a reader sees. name gives the
// name of a speaker.
func turnsOf(segs []domain.MeetingSegment, name func(speakerID string) string) (out []turn) {
	last := ""
	for _, g := range segs {
		if n := len(out); n > 0 && g.SpeakerID == last && g.StartMs-out[n-1].AtMs < 45_000 {
			out[n-1].Text += " " + oneLine(g.Text)
			continue
		}
		out = append(out, turn{g.StartMs, oneLine(name(g.SpeakerID)), oneLine(g.Text)})
		last = g.SpeakerID
	}
	return out
}

// plainTurns writes turns as text, a line for each.
func plainTurns(turns []turn) string {
	var b strings.Builder
	for i, t := range turns {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(t.String())
	}
	return b.String()
}

// clock writes milliseconds as 4:05 or 1:04:05.
func clock(ms int64) string {
	t := ms / 1000
	if t >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
	}
	return fmt.Sprintf("%d:%02d", t/60, t%60)
}

func clockMs(c string) (int64, bool) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(c), "[]"), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var t int64
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, false
		}
		t = t*60 + int64(n)
	}
	return t * 1000, true
}
