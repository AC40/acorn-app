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

	"acorn/internal/backup"
	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/meetings/attendee"
	"acorn/internal/store"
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
func (s *Service) finish(ctx context.Context, r store.MeetingRecord, f *follower) time.Duration {
	if r.Audio == nil {
		if r.Source == domain.MeetingBot {
			if wait, done := s.fromBot(ctx, r, f); !done {
				return wait
			}
		} else if err := s.fetchCal(ctx, r); err != nil {
			if ctx.Err() == nil {
				s.end(ctx, r.ID, problemOf(err, "no_audio", "The recording could not be fetched from Cal.com."))
			}
			return 0
		}
	}
	_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error { r.Detail = "Writing the transcript"; return nil })
	s.transcript(ctx, r.ID, false)
	if ctx.Err() != nil {
		return 0 // goes on after the restart
	}
	s.closeMeeting(ctx, r.ID)
	return 0
}

// fromBot brings the sound and the last lines from Attendee. Without done, the
// meeting is looked at again after wait, or it has ended (0).
func (s *Service) fromBot(ctx context.Context, r store.MeetingRecord, f *follower) (wait time.Duration, done bool) {
	j := s.joiner()
	if j == nil {
		s.end(ctx, r.ID, problem("joiner_not_set_up", "The recording could not be fetched, because joining calls was turned off.", "Set it up again, then try again.", true))
		return 0, false
	}
	// "Try again" starts the wait anew.
	since := r.UpdatedAt
	if r.EndedAt != nil && r.EndedAt.After(since) {
		since = *r.EndedAt
	}
	waited := s.Now().Sub(since)
	b, err := j.client.Bot(ctx, r.Work.JoinerID)
	over := attendee.StatusOf(err) == 404 || err == nil && b.Over()
	switch {
	case over:
	case err != nil:
		if waited < 30*time.Minute {
			return s.soon(), false
		}
	case b.State == attendee.Leaving || b.State == attendee.PostProcessing:
		// It still saves the recording. The last lines come in meanwhile.
		s.lines(ctx, r, j, b, f)
		if waited < 20*time.Minute {
			return s.Poll, false
		}
	default:
		// Acorn could not reach it for a while and gave up, but the call goes on.
		_, _ = s.insist(ctx, r.ID, func(r *store.MeetingRecord) error {
			if r.State == domain.MeetingProcessing {
				r.State, r.Detail, r.EndedAt = domain.MeetingLive, "Live", nil
			}
			return nil
		})
		return time.Millisecond, false
	}
	err = s.fetch(ctx, r, j)
	switch {
	case ctx.Err() != nil || errors.Is(err, store.ErrNotFound):
		return 0, false
	case err == nil:
		s.lastLines(ctx, r, j)
		return 0, ctx.Err() == nil
	case !errors.Is(err, attendee.ErrNoRecording):
		s.Log.Warn("meetings: fetch the recording", "meeting", r.ID, "err", err)
		if waited < 5*time.Minute {
			return min(15*time.Second, 100*s.Poll), false
		}
		s.end(ctx, r.ID, problemOf(err, "no_audio", "The recording could not be fetched."))
		return 0, false
	case !over:
		s.end(ctx, r.ID, problem("no_audio", "The program that joins calls still saves the recording.", "Try again in some minutes.", true))
		return 0, false
	}
	s.lastLines(ctx, r, j)
	if ctx.Err() != nil {
		return 0, false
	}
	s.clear(ctx, leftover{Joiner: r.Work.JoinerID, Meeting: r.ID})
	r, err = s.insist(ctx, r.ID, func(r *store.MeetingRecord) error {
		if r.Transcript.Segments == 0 {
			return errSame
		}
		r.Problem = problem("no_audio", "There is no recording of this call, only the transcript.", "The program that joins calls has none.", false)
		return nil
	})
	if err == nil && r.Transcript.Segments == 0 {
		s.end(ctx, r.ID, problem("no_audio", "The bot was in the call, but there is no recording.", "Nobody may have spoken, or the program that joins calls stopped too early.", false))
		return 0, false
	}
	return 0, err == nil
}

// closeMeeting ends the work on a meeting, and lets the bot write the notes.
func (s *Service) closeMeeting(ctx context.Context, id string) {
	r, err := s.insist(ctx, id, func(r *store.MeetingRecord) error {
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
		return
	}
	if r.Source == domain.MeetingBot && !r.Work.JoinerGone {
		s.clear(ctx, leftover{Joiner: r.Work.JoinerID, Meeting: id})
	}
	if r.Notes.State == domain.PartWriting {
		s.notesSoon(id)
		return
	}
	body := "The recording is saved."
	switch {
	case r.Transcript.Problem != nil:
		body = "The recording is saved. There is no transcript: " + r.Transcript.Problem.Message
	case r.Transcript.Segments == 0:
		body = "The recording is saved. Nobody spoke."
	}
	s.tell(ctx, id, r.Title, body)
}

// saveMix puts the sound of a call into the meeting's folder. load writes it
// to a path and says what it is; put notes what else is known then. It works
// for deleted meetings too, because they can come back.
func (s *Service) saveMix(ctx context.Context, id string, load func(path string) (kind string, err error), put func(r *store.MeetingRecord)) error {
	defer s.lock(id + "/audio")() // a restored meeting is fetched from two sides
	if r, err := s.Store.AnyMeeting(ctx, id); err != nil || r.Audio != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir(id), 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(s.Dir(id), PartMix+".part")
	defer os.Remove(tmp)
	kind, err := load(tmp)
	if err != nil {
		return err
	}
	st, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, s.PartPath(id, PartMix, kind)); err != nil {
		return err
	}
	s.setup.forgetStorage()
	_, err = s.changeAny(ctx, id, func(r *store.MeetingRecord) error {
		r.Audio = &domain.MeetingAudio{Bytes: st.Size(), ContentType: kind}
		r.Work.Parts = map[string]store.MeetingPart{PartMix: {Bytes: st.Size(), ContentType: kind}}
		put(r)
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		_ = s.Drop(id) // deleted for good during the download
	}
	return err
}

// download writes a recording to a new file.
func (s *Service) download(ctx context.Context, from *attendee.Client, f attendee.File, path string) error {
	w, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, _, err = from.Download(ctx, f, &audioFile{f: w, s: s}); err == nil {
		err = w.Sync()
	}
	return errors.Join(err, w.Close())
}

// fetch brings the recording from Attendee.
func (s *Service) fetch(ctx context.Context, r store.MeetingRecord, j *joiner) error {
	const kind = "audio/mpeg"
	var f attendee.File
	return s.saveMix(ctx, r.ID, func(path string) (_ string, err error) {
		if f, err = j.client.File(ctx, r.Work.JoinerID); err != nil {
			return "", err
		}
		return kind, s.download(ctx, j.client, f, path)
	}, func(r *store.MeetingRecord) {
		if f.StartMs > 0 {
			r.Work.ZeroMs = f.StartMs
			at := time.UnixMilli(f.StartMs).UTC()
			r.StartedAt = &at
		}
		if ms := mp3Duration(s.PartPath(r.ID, PartMix, kind)); ms > 0 {
			r.DurationMs = ms
		}
	})
}

// roomLeft makes sure that a file fits on the disk of the data folder and
// leaves a gigabyte free.
func (s *Service) roomLeft(need int64) error {
	d, err := backup.ReadDisk(s.DataDir)
	if err != nil {
		s.Log.Warn("meetings: read the free space of the disk", "err", err)
		return nil
	}
	if d.Free < need+1<<30 {
		return httpx.Err(507, "disk_full", "The disk of the server is nearly full.", fmt.Sprintf("%.1f GB are free. Make room, then try again.", float64(d.Free)/(1<<30)))
	}
	return nil
}

// audioFile is a file that a download goes to. It leaves room on the disk,
// because the database is there too.
type audioFile struct {
	f *os.File
	s *Service
	n int64
}

// Expect is asked before the first byte, when the size is known.
func (a *audioFile) Expect(size int64) error { return a.s.roomLeft(size) }

func (a *audioFile) Write(p []byte) (int, error) {
	const step = 64 << 20
	if a.n/step != (a.n+int64(len(p)))/step {
		if err := a.s.roomLeft(step); err != nil {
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
	for range 30 {
		b, err := j.client.Bot(ctx, r.Work.JoinerID)
		if err != nil {
			return
		}
		if b.TranscriptionState != attendee.InProgress {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Poll):
		}
	}
	us, err := j.client.Transcript(ctx, r.Work.JoinerID, time.Time{})
	if err != nil || len(us) == 0 {
		return
	}
	me := s.meNames(ctx)
	_, _ = s.again(ctx, func() (store.MeetingRecord, error) {
		return s.writeLines(ctx, r.ID, true, func(r *store.MeetingRecord) ([]domain.MeetingSegment, error) {
			nobodyHere(r)
			return utteranceLines(r, us, me), nil
		})
	})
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
