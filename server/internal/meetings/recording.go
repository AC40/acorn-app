package meetings

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

const (
	maxChunk = 8 << 20
	maxPart  = 4 << 30
)

// RecordingRequest starts a recording that a device makes, or takes a file.
type RecordingRequest struct {
	Source    string     `json:"source"`
	BotID     string     `json:"botId"`
	Title     string     `json:"title"`
	App       string     `json:"app"`
	StartedAt *time.Time `json:"startedAt"`
	Language  string     `json:"language"`
	ClientID  string     `json:"clientId"`
}

// Record makes the meeting for a recording. The same clientId again gives
// the same meeting, so a device can ask again after a lost answer.
func (s *Service) Record(ctx context.Context, req RecordingRequest) (domain.Meeting, error) {
	if !slices.Contains([]string{domain.MeetingMac, domain.MeetingRoom, domain.MeetingFile}, req.Source) {
		return domain.Meeting{}, httpx.Invalid("source must be mac, room or file.", "")
	}
	if len(req.ClientID) < 8 || len(req.ClientID) > 100 || strings.HasPrefix(req.ClientID, "cal:") {
		return domain.Meeting{}, httpx.Invalid("clientId is missing.", "")
	}
	s.makeMu.Lock()
	defer s.makeMu.Unlock()
	if r, err := s.Store.MeetingByClient(ctx, req.ClientID); err == nil {
		return r.Meeting, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return domain.Meeting{}, err
	}
	bot, err := s.botFor(ctx, req.BotID)
	if err != nil {
		return domain.Meeting{}, err
	}
	title, app := strings.TrimSpace(req.Title), domain.Truncate(strings.TrimSpace(req.App), 80)
	auto := title == ""
	if auto {
		title = map[string]string{domain.MeetingMac: "Recorded call", domain.MeetingRoom: "Recorded talk", domain.MeetingFile: "Recording"}[req.Source]
		if app != "" {
			title = "Call in " + app
		}
	}
	at := s.Now()
	if req.StartedAt != nil && req.StartedAt.Before(at.Add(time.Minute)) {
		at = req.StartedAt.UTC()
	}
	if !s.on(ctx) {
		return domain.Meeting{}, errOff()
	}
	r := s.newRecord(bot.ID, title, req.Source)
	r.App, r.StartedAt, r.ClientID, r.Work.AutoTitle = app, &at, req.ClientID, auto
	r.State, r.Detail, r.Transcript.State, r.Transcript.Source = domain.MeetingLive, "Recording", domain.PartLive, domain.TranscriptDevice
	r.Transcript.Language = language2(req.Language)
	if req.Source == domain.MeetingFile {
		r.State, r.Detail, r.Transcript.State, r.Transcript.Source = domain.MeetingProcessing, "Sending the file", domain.PartNone, ""
	}
	// The call may be in the calendar: then its title and people are known.
	if req.Source == domain.MeetingMac && auto {
		if c, ok := s.callAt(ctx, at); ok {
			r.Title, r.Work.AutoTitle, r.EventID, r.Work.People, r.Work.EventEnd = c.Title, false, c.ID, c.People, &c.End
		}
	}
	if r, err = s.create(ctx, r); err != nil {
		return r.Meeting, err
	}
	if r.State == domain.MeetingLive {
		s.tellBegun(ctx, r.Meeting)
	}
	return r.Meeting, nil
}

// callAt finds the one call that the calendar has at a time.
func (s *Service) callAt(ctx context.Context, at time.Time) (call, bool) {
	c, err := s.calendar(ctx)
	if err != nil {
		s.Log.Error("meetings: read the calendar", "err", err)
		return call{}, false
	}
	var hits []call
	for _, x := range c.Calls {
		if !x.Declined && at.After(x.Start.Add(-10*time.Minute)) && at.Before(x.End) {
			hits = append(hits, x)
		}
	}
	if len(hits) != 1 {
		return call{}, false
	}
	return hits[0], true
}

// DeviceSegment is a line from the speech recognition of a device.
type DeviceSegment struct {
	Key     string `json:"key"`
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
	Speaker string `json:"speaker"` // me | others
	Text    string `json:"text"`
	Final   bool   `json:"final"`
}

// AddSegments takes lines from the recording device.
func (s *Service) AddSegments(ctx context.Context, id string, in []DeviceSegment) error {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return err
	}
	if r.Source == domain.MeetingBot || r.Source == domain.MeetingCal {
		return httpx.Err(409, "not_a_recording", "This call is not recorded by a device.", "")
	}
	if domain.MeetingEnded(r.State) || r.Transcript.Source == domain.TranscriptScribe {
		return nil // late lines of the device: the better transcript is there
	}
	if len(in) > 500 {
		return httpx.Invalid("At most 500 lines at a time.", "")
	}
	for _, g := range in {
		if g.Key == "" || len(g.Key) > 100 || g.StartMs < 0 {
			return httpx.Invalid("A line needs a key and a time.", "")
		}
		if g.Speaker != domain.SpeakerMe && g.Speaker != domain.SpeakerOthers {
			return httpx.Invalid("speaker must be me or others.", "")
		}
	}
	_, err = s.writeLines(ctx, id, false, func(r *store.MeetingRecord) (segs []domain.MeetingSegment, _ error) {
		for _, g := range in {
			segs = append(segs, domain.MeetingSegment{Key: "d:" + g.Key, SpeakerID: speakerFor(r, g.Speaker, g.Speaker, nil).ID, StartMs: g.StartMs, EndMs: max(g.EndMs, g.StartMs),
				Text: domain.Truncate(strings.TrimSpace(g.Text), 5000), Final: g.Final})
		}
		if r.State == domain.MeetingLive && r.StartedAt != nil {
			s.count(r)
		}
		return segs, nil
	})
	return err
}

func validPart(p string) bool { return p == PartMix || p == PartMe || p == PartOthers }

func (s *Service) uploadPath(id, part string) string { return s.Dir(id) + "/" + part + ".upload" }

// Received says how much of a part is here.
func (s *Service) Received(ctx context.Context, id, part string) (int64, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return 0, err
	}
	if !validPart(part) {
		return 0, httpx.Invalid("The part must be mix, me or others.", "")
	}
	if p, ok := r.Work.Parts[part]; ok {
		return p.Bytes, nil
	}
	st, err := os.Stat(s.uploadPath(id, part))
	if err != nil {
		return 0, nil
	}
	return st.Size(), nil
}

// Upload adds bytes to a part.
func (s *Service) Upload(ctx context.Context, id, part, contentType string, offset, total int64, body io.Reader) (int64, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return 0, err
	}
	switch {
	case !validPart(part):
		return 0, httpx.Invalid("The part must be mix, me or others.", "")
	case r.Source == domain.MeetingBot || r.Source == domain.MeetingCal:
		return 0, httpx.Err(409, "not_a_recording", "This call is not recorded by a device.", "")
	case s.PartPath(id, part, contentType) == "":
		return 0, httpx.Err(415, "unknown_type", "Acorn does not know this kind of audio.", "Use M4A, MP3, WAV, FLAC, OGG, WebM, MP4 or MOV.")
	case total <= 0 || total > maxPart || offset < 0 || offset > total:
		return 0, httpx.Invalid("The size of the file is not possible.", "At most 4 GB.")
	}
	defer s.lock("upload:" + id + part)()
	if r, err = s.Store.Meeting(ctx, id); err != nil {
		return 0, err
	}
	if p, ok := r.Work.Parts[part]; ok && p.Bytes == total {
		return total, nil // all there: a repeated request
	}
	if offset == 0 {
		if err := s.roomLeft(total); err != nil {
			return 0, err
		}
	}
	if err := os.MkdirAll(s.Dir(id), 0o700); err != nil {
		return 0, err
	}
	path := s.uploadPath(id, part)
	have := int64(0)
	if st, err := os.Stat(path); err == nil {
		have = st.Size()
	}
	if offset > have {
		f := httpx.Err(409, "wrong_offset", "The upload goes on at another place.", "")
		f.Details = map[string]any{"received": have}
		return have, f
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return have, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return have, err
	}
	n, err := io.Copy(f, io.LimitReader(body, min(maxChunk, total-offset)+1))
	at := offset + n
	if err != nil {
		return max(have, at), err
	}
	if n > maxChunk || at > total {
		_ = f.Truncate(have)
		return have, httpx.Err(413, "too_large", "Too much was sent at once.", "At most 8 MB a request.")
	}
	if at < have && offset == 0 {
		// A new recording under the same name starts from the front.
		if err := f.Truncate(at); err != nil {
			return have, err
		}
	} else {
		at = max(at, have)
	}
	if at < total {
		return at, nil
	}
	if err := f.Sync(); err != nil {
		return at, err
	}
	if err := os.Rename(path, s.PartPath(id, part, contentType)); err != nil {
		return at, err
	}
	s.setup.forgetStorage()
	_, err = s.change(ctx, id, func(r *store.MeetingRecord) error {
		if r.Work.Parts == nil {
			r.Work.Parts = map[string]store.MeetingPart{}
		}
		r.Work.Parts[part] = store.MeetingPart{Bytes: total, ContentType: cleanType(contentType)}
		return nil
	})
	return total, err
}

// FinishRequest says that a recording is over and what was sent.
type FinishRequest struct {
	DurationMs int64            `json:"durationMs"`
	Parts      map[string]int64 `json:"parts"`
	EndedAt    *time.Time       `json:"endedAt"`
}

// Finish closes a recording; the work on it begins.
func (s *Service) Finish(ctx context.Context, id string, req FinishRequest) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	if r.Source == domain.MeetingBot || r.Source == domain.MeetingCal {
		return r.Meeting, httpx.Err(409, "not_a_recording", "This call is not recorded by a device.", "")
	}
	if r.Audio != nil && r.State != domain.MeetingLive && r.State != domain.MeetingPaused {
		return r.Meeting, nil // asked twice
	}
	if _, ok := req.Parts[PartMix]; !ok {
		return r.Meeting, httpx.Invalid("parts must hold mix.", "")
	}
	var missing []string
	for p, n := range req.Parts {
		if have, ok := r.Work.Parts[p]; !ok || have.Bytes != n {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		f := httpx.Err(409, "audio_missing", "The audio is not complete yet.", "Send the rest first.")
		f.Details = map[string]any{"parts": missing}
		return r.Meeting, f
	}
	r, err = s.change(ctx, id, func(r *store.MeetingRecord) error {
		for p := range r.Work.Parts {
			if _, ok := req.Parts[p]; !ok {
				delete(r.Work.Parts, p)
			}
		}
		mix := r.Work.Parts[PartMix]
		at := s.Now()
		if req.EndedAt != nil && req.EndedAt.Before(at) {
			at = req.EndedAt.UTC()
		}
		r.EndedAt, r.DurationMs = &at, max(req.DurationMs, 0)
		if r.DurationMs == 0 && mix.ContentType == "audio/mpeg" {
			r.DurationMs = mp3Duration(s.PartPath(r.ID, PartMix, mix.ContentType))
		}
		r.Audio = &domain.MeetingAudio{Bytes: mix.Bytes, ContentType: mix.ContentType}
		r.State, r.Detail, r.Problem = domain.MeetingProcessing, "Saving the recording", nil
		return nil
	})
	if err == nil {
		s.watch(id)
	}
	return r.Meeting, err
}

// closeStale ends recordings whose device has been silent for half a day.
func (s *Service) closeStale(ctx context.Context) {
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Phase: store.OpenMeetings})
	if err != nil {
		return
	}
	for _, r := range open {
		if r.Source != domain.MeetingBot && r.Source != domain.MeetingCal && r.Audio == nil && s.Now().Sub(r.UpdatedAt) > 12*time.Hour {
			if _, err := s.Abandon(ctx, r.ID); err != nil {
				s.Log.Warn("meetings: close a recording", "err", err)
			}
		}
	}
}

// Abandon ends a recording whose device never came back with the audio.
// What the device wrote down stays.
func (s *Service) Abandon(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if domain.MeetingEnded(r.State) || r.Audio != nil || r.Source == domain.MeetingBot || r.Source == domain.MeetingCal {
			return errSame
		}
		at := s.Now()
		r.EndedAt = &at
		r.Transcript.State = domain.PartFinal
		if r.Transcript.Segments == 0 {
			r.State, r.Detail, r.Transcript.State = domain.MeetingCancelled, "No audio came", domain.PartNone
			return nil
		}
		r.State, r.Detail = domain.MeetingDone, ""
		r.Problem = problem("no_audio", "The device did not send the audio.", "When it is still there, the app sends it as soon as it can.", false)
		return nil
	})
	return r.Meeting, err
}
