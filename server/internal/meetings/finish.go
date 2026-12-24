package meetings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/meetings/attendee"
	"acorn/internal/store"
	"acorn/internal/voice"
)

// Parts of a recording.
const (
	PartMix    = "mix"
	PartMe     = "me"
	PartOthers = "others"
)

var extensions = map[string]string{
	"audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/x-m4a": ".m4a", "audio/aac": ".aac", "audio/wav": ".wav", "audio/x-wav": ".wav",
	"audio/flac": ".flac", "audio/x-flac": ".flac", "audio/ogg": ".ogg", "audio/webm": ".webm", "audio/x-caf": ".caf", "video/mp4": ".mp4", "video/quicktime": ".mov", "video/webm": ".webm",
}

func cleanType(t string) string {
	if m, _, err := mime.ParseMediaType(t); err == nil {
		t = m
	}
	return strings.ToLower(t)
}

// PartPath is the file of a part ("" when its type is not known).
func (s *Service) PartPath(id, part, contentType string) string {
	ext := extensions[cleanType(contentType)]
	if ext == "" {
		return ""
	}
	return filepath.Join(s.Dir(id), part+ext)
}

// finish takes a call that is over to its end: the sound, the lines, the
// notes. Each step can run again, so a restart or "Try again" goes on where
// it stopped.
func (s *Service) finish(ctx context.Context, r store.MeetingRecord) time.Duration {
	later := func(d time.Duration) time.Duration {
		if ctx.Err() != nil {
			return 0
		}
		return d
	}
	if r.Source == domain.MeetingBot && r.Audio == nil {
		j := s.joiner()
		if j == nil {
			s.end(ctx, r.ID, problem("joiner_not_set_up", "The recording could not be fetched, because joining calls was turned off.", "Set it up again, then try again.", true))
			return 0
		}
		// "Try again" starts the wait anew.
		since := r.UpdatedAt
		if r.EndedAt != nil && r.EndedAt.After(since) {
			since = *r.EndedAt
		}
		b, err := j.client.Bot(ctx, r.Work.JoinerID)
		over := attendee.StatusOf(err) == 404 || err == nil && b.Over()
		switch {
		case err == nil && !over && b.State != attendee.Leaving && b.State != attendee.PostProcessing:
			// Acorn could not reach it for a while and gave up, but the call goes on.
			_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
				if r.State == domain.MeetingProcessing {
					r.State, r.Detail, r.EndedAt = domain.MeetingLive, "Live", nil
				}
				return nil
			})
			return later(time.Millisecond)
		case err == nil && !over:
			// It still saves the recording. The last lines come in meanwhile.
			s.lines(ctx, &r, j, b)
			if s.Now().Sub(since) < 20*time.Minute {
				return later(s.Poll)
			}
		case err != nil && !over:
			if s.Now().Sub(since) < 30*time.Minute {
				return later(10 * time.Second)
			}
		}
		if err := s.fetch(ctx, r, j); err != nil && ctx.Err() == nil {
			if !errors.Is(err, attendee.ErrNoRecording) {
				s.Log.Warn("meetings: fetch the recording", "meeting", r.ID, "err", err)
				if s.Now().Sub(since) < 5*time.Minute {
					return later(15 * time.Second)
				}
				s.end(ctx, r.ID, problemOf(err, "no_audio", "The recording could not be fetched."))
				return 0
			}
			if !over {
				s.end(ctx, r.ID, problem("no_audio", "The program that joins calls still saves the recording.", "Try again in some minutes.", true))
				return 0
			}
			s.clear(ctx, leftover{Joiner: r.Work.JoinerID, Meeting: r.ID})
			if r.Transcript.Segments == 0 {
				s.end(ctx, r.ID, problem("no_audio", "The bot was in the call, but there is no recording.", "Nobody may have spoken, or the program that joins calls stopped too early.", false))
				return 0
			}
			_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
				r.Problem = problem("no_audio", "There is no recording of this call, only the transcript.", "The program that joins calls has none.", false)
				return nil
			})
		}
		if ctx.Err() != nil {
			return 0
		}
		if r, err = s.Store.Meeting(ctx, r.ID); err != nil {
			return 0
		}
		s.lastLines(ctx, r, j)
		if r, err = s.Store.Meeting(ctx, r.ID); err != nil || ctx.Err() != nil {
			return 0
		}
	}
	if r.Source == domain.MeetingCal && r.Audio == nil {
		if err := s.fetchCal(ctx, r); err != nil {
			if ctx.Err() == nil {
				s.end(ctx, r.ID, problemOf(err, "no_audio", "The recording could not be fetched from Cal.com."))
			}
			return 0
		}
	}
	_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error { r.Detail = "Writing the transcript"; return nil })
	s.transcript(ctx, r.ID, false)
	if ctx.Err() != nil {
		return 0
	}
	r, err := s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		if r.State != domain.MeetingProcessing {
			return errSame
		}
		r.State, r.Detail = domain.MeetingDone, ""
		if r.Transcript.State == domain.PartLive || r.Transcript.State == domain.PartWorking {
			r.Transcript.State = domain.PartFinal
		}
		if r.Transcript.Segments > 0 && s.Settings(ctx).WriteNotes && r.Notes.State != domain.PartReady {
			r.Notes.State, r.Notes.Problem = domain.PartWriting, nil
		}
		return nil
	})
	if err != nil {
		return 0
	}
	if r.Source == domain.MeetingBot && !r.Work.JoinerGone {
		s.clear(ctx, leftover{Joiner: r.Work.JoinerID, Meeting: r.ID})
	}
	s.forgetSince(r.ID)
	if r.Notes.State == domain.PartWriting {
		s.notesSoon(r.ID)
		return 0
	}
	body := "The recording is saved."
	switch {
	case r.Transcript.Problem != nil:
		body = "The recording is saved. There is no transcript: " + r.Transcript.Problem.Message
	case r.Transcript.Segments == 0:
		body = "The recording is saved. Nobody spoke."
	}
	s.tell(ctx, r.ID, r.Title, body)
	return 0
}

// fetch brings the recording from Attendee into the meeting's folder.
func (s *Service) fetch(ctx context.Context, r store.MeetingRecord, j *joiner) error {
	defer s.lock(r.ID + "/audio")() // a restored meeting is fetched from two sides
	if now, err := s.record(ctx, r.ID); err != nil || now.Audio != nil {
		return err
	}
	f, err := j.client.File(ctx, r.Work.JoinerID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir(r.ID), 0o700); err != nil {
		return err
	}
	part := filepath.Join(s.Dir(r.ID), PartMix+".part")
	w, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, n, err := j.client.Download(ctx, f, &audioFile{f: w, dir: s.DataDir})
	if err == nil {
		err = w.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(part)
		return err
	}
	const kind = "audio/mpeg"
	if err := os.Rename(part, s.PartPath(r.ID, PartMix, kind)); err != nil {
		return err
	}
	ms := mp3Duration(s.PartPath(r.ID, PartMix, kind))
	_, err = s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		r.Audio = &domain.MeetingAudio{Bytes: n, ContentType: kind}
		if f.StartMs > 0 {
			r.Work.ZeroMs = f.StartMs
			at := time.UnixMilli(f.StartMs).UTC()
			r.StartedAt = &at
		}
		if ms > 0 {
			r.DurationMs = ms
		}
		r.Work.Parts = map[string]store.MeetingPart{PartMix: {Bytes: n, ContentType: kind}}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		if _, err := s.Store.AnyMeeting(ctx, r.ID); errors.Is(err, store.ErrNotFound) {
			_ = s.Drop(r.ID) // deleted for good during the download
		}
	}
	return err
}

// audioFile is a file that a download goes to. It leaves room on the disk,
// because the database is there too.
type audioFile struct {
	f   *os.File
	dir string
	n   int64
}

// Expect is asked before the first byte, when the size is known.
func (a *audioFile) Expect(size int64) error { return roomLeft(a.dir, size) }

func (a *audioFile) Write(p []byte) (int, error) {
	const step = 64 << 20
	if a.n/step != (a.n+int64(len(p)))/step {
		if err := roomLeft(a.dir, step); err != nil {
			return 0, err
		}
	}
	n, err := a.f.Write(p)
	a.n += int64(n)
	return n, err
}

// lastLines takes over the whole transcript of a bot once more: the start of
// the audio is known now, and late lines are there.
func (s *Service) lastLines(ctx context.Context, r store.MeetingRecord, j *joiner) {
	var us []attendee.Utterance
	var err error
	for range 30 {
		var b attendee.Bot
		if b, err = j.client.Bot(ctx, r.Work.JoinerID); err != nil {
			return
		}
		if b.TranscriptionState != "in_progress" {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Poll):
		}
	}
	if us, err = j.client.Transcript(ctx, r.Work.JoinerID, time.Time{}); err != nil || len(us) == 0 {
		return
	}
	known := s.meNames(ctx)
	ids := map[string]string{}
	fresh, err := s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		for _, u := range us {
			ids[u.SpeakerName] = speakerFor(&r.Meeting, u.SpeakerName, known).ID
		}
		for i := range r.Speakers {
			r.Speakers[i].Here = false
		}
		return nil
	})
	if err != nil {
		return
	}
	c, err := s.putSegments(ctx, r.ID, utteranceLines(us, ids, zeroFor(fresh.Work)), true)
	if err == nil {
		_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error { r.Transcript.Segments = c.Count; return nil })
	}
}

// Transcribe makes a new transcript from the audio.
func (s *Service) Transcribe(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	if r.Audio == nil {
		return r.Meeting, fault(409, "no_audio", "There is no audio for this meeting.", "")
	}
	if !domain.MeetingEnded(r.State) {
		return r.Meeting, fault(409, "still_running", "This meeting is not over yet.", "Wait until it is.")
	}
	if !s.Speech.Ready(ctx) {
		return r.Meeting, fault(409, "voice_needs_key", "Writing audio down needs an ElevenLabs key.", "Add it in Settings › Voice.")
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
	r, err := s.Store.Meeting(ctx, id)
	if err != nil || r.Audio == nil {
		return
	}
	if r.Transcript.Source == domain.TranscriptCal && !again {
		return
	}
	if r.Source == domain.MeetingBot && !r.Work.Captions && r.Work.Refused == 0 && !again {
		return
	}
	done := func(source, lang string, count int, p *domain.Problem) {
		_, _ = s.change(ctx, id, func(r *store.MeetingRecord) error {
			r.Transcript.Problem = p
			switch {
			case p == nil:
				r.Transcript.State, r.Transcript.Source, r.Transcript.Segments = domain.PartFinal, source, count
				r.Work.Refused, r.Work.RefusedBy = 0, ""
				if lang = language2(lang); lang != "" {
					r.Transcript.Language = lang
				}
			case r.Transcript.Segments > 0: // the older lines stay
				r.Transcript.State = domain.PartFinal
			default:
				r.Transcript.State = domain.PartFailed
			}
			return nil
		})
	}
	if !s.Speech.Ready(ctx) {
		if r.Transcript.Segments > 0 {
			done(r.Transcript.Source, "", r.Transcript.Segments, nil)
			return
		}
		done("", "", 0, problem("voice_needs_key", "Writing audio down needs an ElevenLabs key.", "Add it in Settings › Voice, then try again.", true))
		return
	}
	segs, speakers, lang, err := s.write(ctx, r)
	if ctx.Err() != nil {
		return // goes on after the restart
	}
	if err != nil {
		s.Log.Warn("meetings: transcript", "meeting", id, "err", err)
		done("", "", 0, problemOf(err, "transcript_failed", "The audio could not be written down."))
		return
	}
	if _, err := s.change(ctx, id, func(r *store.MeetingRecord) error { r.Speakers = speakers; return nil }); err != nil {
		return
	}
	c, err := s.putSegments(ctx, id, segs, true)
	if err != nil {
		done("", "", 0, problemOf(err, "transcript_failed", "The transcript could not be saved."))
		return
	}
	done(domain.TranscriptScribe, lang, c.Count, nil)
}

// write asks ElevenLabs for the lines of a meeting and finds out who speaks.
func (s *Service) write(ctx context.Context, r store.MeetingRecord) ([]domain.MeetingSegment, []domain.MeetingSpeaker, string, error) {
	set := s.Settings(ctx)
	names := append([]string{}, r.Work.People...)
	for _, sp := range r.Speakers {
		if sp.Named || r.Source == domain.MeetingBot {
			names = append(names, sp.Name)
		}
	}
	names = append(names, r.Title)
	ask := func(part string, diarize bool, most int) (voice.ScribeResult, error) {
		p := r.Work.Parts[part]
		f, err := os.Open(s.PartPath(r.ID, part, p.ContentType))
		if err != nil {
			return voice.ScribeResult{}, err
		}
		defer f.Close()
		return s.Speech.Write(ctx, voice.ScribeRequest{Name: filepath.Base(f.Name()), Audio: f, Diarize: diarize, Speakers: most, Language: set.Language, Names: names})
	}
	m := r.Meeting
	m.Speakers = append([]domain.MeetingSpeaker{}, r.Speakers...)
	_, me := r.Work.Parts[PartMe]
	_, others := r.Work.Parts[PartOthers]
	if me && others {
		type answer struct {
			res voice.ScribeResult
			err error
		}
		ch := make(chan answer, 1)
		go func() {
			res, err := ask(PartMe, false, 0)
			ch <- answer{res, err}
		}()
		they, err := ask(PartOthers, true, 0)
		mine := <-ch
		if err = errors.Join(err, mine.err); err != nil {
			return nil, nil, "", err
		}
		myself := speakerFor(&m, "me", nil)
		if !myself.Named {
			myself.Name = "Me"
		}
		myself.IsMe = true
		meID := myself.ID
		theirs := scribeLines("o", they, func(sp string) string { return s.voiceOf(&m, sp).ID })
		own := scribeLines("m", mine.res, func(string) string { return meID })
		segs := append(theirs, dropEcho(own, theirs)...)
		dropSpeakers(&m, segs)
		lang := they.Language
		if lang == "" {
			lang = mine.res.Language
		}
		return segs, m.Speakers, lang, nil
	}
	res, err := ask(PartMix, true, 0)
	if err != nil {
		return nil, nil, "", err
	}
	// The call knew who spoke when; ElevenLabs only knows the voices.
	voices := map[string]string{}
	if r.Source == domain.MeetingBot || r.Transcript.Source == domain.TranscriptScribe {
		old, _, _, err := s.Store.Segments(ctx, r.ID, 0)
		if err != nil {
			return nil, nil, "", err
		}
		voices = matchVoices(scribeLines("x", res, func(sp string) string { return sp }), old)
	}
	segs := scribeLines("x", res, func(sp string) string {
		if id := voices[sp]; id != "" {
			return id
		}
		return s.voiceOf(&m, sp).ID
	})
	dropSpeakers(&m, segs)
	return segs, m.Speakers, res.Language, nil
}

// voiceOf is the speaker for a voice that ElevenLabs told apart.
func (s *Service) voiceOf(m *domain.Meeting, sp string) *domain.MeetingSpeaker {
	if sp == "" {
		sp = "speaker_0"
	}
	known := len(m.Speakers)
	x := speakerFor(m, sp, nil)
	if len(m.Speakers) > known {
		n := 1
		for _, o := range m.Speakers[:known] {
			if strings.HasPrefix(o.Label, "speaker_") {
				n++
			}
		}
		x.Name = fmt.Sprintf("Speaker %d", n)
	}
	return x
}

// dropSpeakers removes speakers without a line that nobody has named and
// who were only voices.
func dropSpeakers(m *domain.Meeting, segs []domain.MeetingSegment) {
	has := map[string]bool{}
	for _, g := range segs {
		has[g.SpeakerID] = true
	}
	out := m.Speakers[:0]
	for _, sp := range m.Speakers {
		if has[sp.ID] || !strings.HasPrefix(sp.Label, "speaker_") && sp.Label != "me" && sp.Label != "others" {
			out = append(out, sp)
		}
	}
	m.Speakers = out
}

// scribeLines cuts a result into lines: a new one for each speaker, after a
// pause, and after a sentence when the line is long.
func scribeLines(prefix string, res voice.ScribeResult, id func(speaker string) string) []domain.MeetingSegment {
	const pause = 1600 // ms
	var out []domain.MeetingSegment
	var words []timedWord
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
		t := timedWord{w.Text, int64(w.Start * 1000), int64(w.End * 1000)}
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

// mp3Duration reads the length of an mp3 with a constant bit rate from its
// size and first frame, or from its Xing header (0 = not known).
func mp3Duration(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0
	}
	head := make([]byte, 10)
	if _, err := io.ReadFull(f, head); err != nil {
		return 0
	}
	var skip int64
	if string(head[:3]) == "ID3" {
		skip = 10 + int64(head[6]&0x7f)<<21 + int64(head[7]&0x7f)<<14 + int64(head[8]&0x7f)<<7 + int64(head[9]&0x7f)
	}
	buf := make([]byte, 8192)
	n, _ := f.ReadAt(buf, skip)
	buf = buf[:n]
	for i := 0; i+200 < len(buf); i++ {
		if buf[i] != 0xff || buf[i+1]&0xe0 != 0xe0 {
			continue
		}
		version, layer := buf[i+1]>>3&3, buf[i+1]>>1&3
		rate, freq := int(buf[i+2]>>4), int(buf[i+2]>>2&3)
		if version == 1 || layer != 1 || rate == 0 || rate == 15 || freq == 3 {
			continue
		}
		kbit := []int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[rate]
		hz, samples := []int{44100, 48000, 32000}[freq], 1152
		if version != 3 {
			kbit = []int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[rate]
			hz, samples = hz/2, 576
			if version == 0 {
				hz /= 2
			}
		}
		for _, off := range []int{36, 21, 13} {
			x := i + off
			if x+12 <= len(buf) && (string(buf[x:x+4]) == "Xing" || string(buf[x:x+4]) == "Info") && buf[x+7]&1 == 1 {
				frames := int64(buf[x+8])<<24 | int64(buf[x+9])<<16 | int64(buf[x+10])<<8 | int64(buf[x+11])
				return frames * int64(samples) * 1000 / int64(hz)
			}
		}
		return (st.Size() - skip - int64(i)) * 8 / int64(kbit)
	}
	return 0
}
