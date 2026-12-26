package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/meetings/attendee"
	"acorn/internal/store"
)

// Calls that Cal.com Video recorded come over Cal.com's API: a bot cannot
// join them, but the recordings are there afterwards.

type calAccount struct {
	URL   string    `json:"url"`
	Key   string    `json:"key"`
	Since time.Time `json:"since"` // calls that ended before are not fetched
}

const calHost = "https://api.cal.com"

// calAccount returns the account at Cal.com; without a Key there is none.
func (s *Service) calAccount(ctx context.Context) (calAccount, error) {
	return load[calAccount](ctx, s.Store.OpenSetting, keyCal)
}

type calError struct {
	Status int
	Body   string
}

func (e *calError) Error() string { return fmt.Sprintf("Cal.com: %d: %s", e.Status, e.Body) }

var calClient = &http.Client{Timeout: 40 * time.Second}

func (a calAccount) get(ctx context.Context, path, version string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", a.URL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Key)
	if version != "" {
		req.Header.Set("cal-api-version", version)
	}
	res, err := calClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		return &calError{res.StatusCode, domain.Truncate(strings.TrimSpace(string(raw)), 300)}
	}
	return json.Unmarshal(raw, out)
}

// ConnectCal keeps a Cal.com key after trying it.
func (s *Service) ConnectCal(ctx context.Context, key, address string) error {
	a := calAccount{URL: strings.TrimRight(strings.TrimSpace(address), "/"), Key: strings.TrimSpace(key), Since: s.Now().AddDate(0, 0, -14)}
	if a.URL == "" {
		a.URL = calHost
	}
	a.URL = strings.TrimSuffix(a.URL, "/v2")
	if u, err := url.Parse(a.URL); err != nil || u.Host == "" {
		return httpx.Invalid("This is not an address.", "Leave it empty for cal.com.")
	}
	if a.Key == "" {
		return httpx.Invalid("The key is missing.", "Make one in Cal.com under Settings › Developer › API keys.")
	}
	var me struct{}
	if err := a.get(ctx, "/v2/me", "", &me); err != nil {
		var ce *calError
		if errors.As(err, &ce) && (ce.Status == 401 || ce.Status == 403) {
			return httpx.Err(400, "cal_refused", "Cal.com does not accept this key.", "Make a new one in Cal.com under Settings › Developer › API keys.")
		}
		return httpx.Err(502, "cal_unreachable", "Cal.com does not answer.", "Try again later.")
	}
	if err := s.Store.SealSetting(ctx, keyCal, string(domain.MustJSON(a))); err != nil {
		return err
	}
	s.setCalProblem(nil)
	s.publishSetup(ctx)
	s.spawn(s.importCal)
	return nil
}

// DisconnectCal forgets the key. What was fetched stays.
func (s *Service) DisconnectCal(ctx context.Context) error {
	if err := s.Store.SealSetting(ctx, keyCal, ""); err != nil {
		return err
	}
	s.setCalProblem(nil)
	s.publishSetup(ctx)
	return nil
}

func (s *Service) setCalProblem(p *domain.Problem) {
	s.setup.mu.Lock()
	s.setup.calProblem = p
	s.setup.mu.Unlock()
}

type calPerson struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type calBooking struct {
	UID        string      `json:"uid"`
	Title      string      `json:"title"`
	Status     string      `json:"status"`
	Start      time.Time   `json:"start"`
	End        time.Time   `json:"end"`
	Location   string      `json:"location"`
	MeetingURL string      `json:"meetingUrl"`
	Hosts      []calPerson `json:"hosts"`
	Attendees  []calPerson `json:"attendees"`
}

type calRecording struct {
	ID       string  `json:"id"`
	StartTs  float64 `json:"startTs"`
	Status   string  `json:"status"`
	Duration float64 `json:"duration"`
	Link     string  `json:"downloadLink"`
}

func (b calBooking) video() bool {
	for _, l := range []string{b.Location, b.MeetingURL} {
		if strings.Contains(l, "/video/") || strings.Contains(l, "daily") || strings.HasPrefix(l, "integrations:daily") {
			return true
		}
	}
	return false
}

func (a calAccount) recordings(ctx context.Context, uid string) ([]calRecording, error) {
	var out struct {
		Data []calRecording `json:"data"`
	}
	err := a.get(ctx, "/v2/bookings/"+url.PathEscape(uid)+"/recordings", "2026-02-25", &out)
	return out.Data, err
}

// importCal looks for new recordings at Cal.com.
func (s *Service) importCal(ctx context.Context) {
	a, err := s.calAccount(ctx)
	if err == nil {
		if a.Key == "" {
			return
		}
		err = s.importFrom(ctx, a)
	}
	if ctx.Err() != nil {
		return
	}
	var p *domain.Problem
	if err != nil {
		s.Log.Warn("meetings: Cal.com", "err", err)
		p = problem("cal_unreachable", "The recordings at Cal.com could not be read.", "Acorn tries again in some minutes.", true)
		var ce *calError
		if errors.As(err, &ce) && (ce.Status == 401 || ce.Status == 403) {
			p = problem("cal_refused", "Cal.com does not accept the key any more.", "Connect Cal.com again with a new key.", false)
		}
	}
	s.setCalProblem(p)
	s.publishSetup(ctx)
}

// keyCalSeen holds since when Cal.com is connected, and the last good look.
const keyCalSeen = "meetings_cal_seen"

func (s *Service) importFrom(ctx context.Context, a calAccount) error {
	bot, err := s.botFor(ctx, "")
	if errors.Is(err, errNoBot) {
		return nil // the calls come when there is one
	}
	if err != nil {
		return err
	}
	now := s.Now()
	// A recording is ready some minutes after the call; after two days
	// without one there was none. The two days count from the last look that
	// worked: the server can have been off.
	after := a.Since
	seen, err := s.Store.Setting(ctx, keyCalSeen)
	if err != nil {
		return err
	}
	if since, last, _ := strings.Cut(seen, " "); since == a.Since.Format(time.RFC3339) {
		if at, err := time.Parse(time.RFC3339, last); err == nil {
			after = at.Add(-48 * time.Hour)
		}
	}
	cursor := ""
	for range 20 {
		q := url.Values{"status": {"past"}, "limit": {"100"}, "sortStart": {"desc"}, "afterStart": {after.Add(-12 * time.Hour).UTC().Format(time.RFC3339)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Data       []calBooking `json:"data"`
			Pagination struct {
				Next string `json:"nextCursor"`
				More bool   `json:"hasMore"`
			} `json:"pagination"`
		}
		if err := a.get(ctx, "/v2/bookings?"+q.Encode(), "2026-05-01", &page); err != nil {
			return err
		}
		for _, b := range page.Data {
			if b.Status != "accepted" || !b.video() || b.End.After(now) || b.End.Before(after) {
				continue
			}
			recs, err := a.recordings(ctx, b.UID)
			if err != nil {
				var ce *calError
				if errors.As(err, &ce) && ce.Status != 401 && ce.Status != 403 && ce.Status != 429 {
					continue // this booking has none
				}
				return err
			}
			for _, r := range recs {
				if err := s.takeCal(ctx, bot, b, r); err != nil {
					return err
				}
			}
		}
		if cursor = page.Pagination.Next; !page.Pagination.More || cursor == "" {
			break
		}
	}
	return s.Store.SetSetting(ctx, keyCalSeen, a.Since.Format(time.RFC3339)+" "+now.UTC().Format(time.RFC3339))
}

func (s *Service) takeCal(ctx context.Context, bot domain.Bot, b calBooking, rec calRecording) error {
	client := "cal:" + b.UID + ":" + rec.ID
	if rec.ID == "" || rec.Status != "" && rec.Status != "finished" {
		return nil
	}
	if _, err := s.Store.MeetingByClient(ctx, client); err == nil {
		return nil // there already, or deleted by the user
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	r := s.newRecord(bot.ID, titleOr(b.Title, domain.PlatformCal), domain.MeetingCal)
	r.Work.AutoTitle = strings.TrimSpace(b.Title) == ""
	r.Platform, r.State, r.Detail, r.ClientID = domain.PlatformCal, domain.MeetingProcessing, "Fetching the recording", client
	r.Work.CalUID = b.UID + " " + rec.ID
	start := b.Start.UTC()
	if rec.StartTs > 1e9 {
		start = time.Unix(int64(rec.StartTs), 0).UTC()
	}
	end := start.Add(time.Duration(rec.Duration) * time.Second)
	r.StartedAt, r.EndedAt, r.DurationMs = &start, &end, int64(rec.Duration*1000)
	for _, p := range slices.Concat(b.Hosts, b.Attendees) {
		if p.Name != "" && !slices.Contains(r.Work.People, p.Name) {
			r.Work.People = append(r.Work.People, p.Name)
		}
	}
	_, err := s.create(ctx, r)
	return err
}

// fetchCal brings a recording from Cal.com into the meeting's folder.
func (s *Service) fetchCal(ctx context.Context, r store.MeetingRecord) error {
	a, err := s.calAccount(ctx)
	if err != nil {
		return err
	}
	if a.Key == "" {
		return httpx.Err(409, "cal_not_connected", "Cal.com is not connected any more.", "Connect it in Settings › Meetings, then try again.")
	}
	uid, rid, _ := strings.Cut(r.Work.CalUID, " ")
	recs, err := a.recordings(ctx, uid) // links are good for one hour only
	if err != nil {
		return err
	}
	i := slices.IndexFunc(recs, func(x calRecording) bool { return x.ID == rid })
	if i < 0 || recs[i].Link == "" {
		return attendee.ErrNoRecording
	}
	return s.saveMix(ctx, r.ID, func(path string) (string, error) {
		if err := s.download(ctx, &attendee.Client{}, attendee.File{URL: recs[i].Link}, path); err != nil {
			return "", err
		}
		if onlySound(ctx, path) {
			return "audio/mp4", nil
		}
		return "video/mp4", nil
	}, func(*store.MeetingRecord) {})
}

// onlySound takes the picture out of a video, when ffmpeg is there: an hour is
// then 60 MB and not 600.
func onlySound(ctx context.Context, path string) bool {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return false
	}
	out := path + ".m4a"
	defer os.Remove(out)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	if err := exec.CommandContext(ctx, ff, "-nostdin", "-y", "-loglevel", "error", "-i", path, "-vn", "-ac", "1", "-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", "-f", "ipod", out).Run(); err != nil {
		return false
	}
	return os.Rename(out, path) == nil
}

// calTranscript takes the transcript that Cal.com wrote, for users without an
// ElevenLabs key. found is false when Cal.com has none.
func (s *Service) calTranscript(ctx context.Context, r store.MeetingRecord) (found bool, err error) {
	a, err := s.calAccount(ctx)
	if err != nil || a.Key == "" {
		return false, err
	}
	uid, _, _ := strings.Cut(r.Work.CalUID, " ")
	var links struct {
		Data []string `json:"data"`
	}
	if err := a.get(ctx, "/v2/bookings/"+url.PathEscape(uid)+"/transcripts", "2026-02-25", &links); err != nil || len(links.Data) == 0 {
		var ce *calError
		if errors.As(err, &ce) && ce.Status == 404 {
			return false, nil
		}
		return false, err
	}
	raw, err := readSigned(ctx, links.Data[0])
	if err != nil {
		return false, err
	}
	cues := parseVTT(raw)
	if len(cues) == 0 {
		return false, nil
	}
	me := s.meNames(ctx)
	_, err = s.again(ctx, func() (store.MeetingRecord, error) {
		return s.writeLines(ctx, r.ID, true, func(r *store.MeetingRecord) (segs []domain.MeetingSegment, _ error) {
			for i, c := range cues {
				segs = append(segs, domain.MeetingSegment{Key: "c" + strconv.Itoa(i), SpeakerID: speakerFor(r, domain.SpeakerPerson, c.speaker, me).ID, StartMs: c.start, EndMs: c.end, Text: c.text, Final: true})
			}
			r.Transcript.State, r.Transcript.Source, r.Transcript.Problem = domain.PartFinal, domain.TranscriptCal, nil
			return segs, nil
		})
	})
	return true, err
}

// readSigned loads a file from a link that needs no key. Errors do not hold
// the link: whoever has it can load the file.
func readSigned(ctx context.Context, link string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return "", errors.New("the link to the transcript is not valid")
	}
	res, err := calClient.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return "", fmt.Errorf("load the transcript: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", &calError{res.StatusCode, "the transcript is not given"}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	return string(raw), err
}

type cue struct {
	start, end    int64
	speaker, text string
}

var (
	vttTime  = regexp.MustCompile(`^((?:\d+:)?\d+:\d+[.,]\d+)\s+-->\s+((?:\d+:)?\d+:\d+[.,]\d+)`)
	vttVoice = regexp.MustCompile(`^<v\s+([^>]+)>`)
	vttTag   = regexp.MustCompile(`</?[a-z][^>]*>`)
	vttName  = regexp.MustCompile(`^([^:]{1,60}):\s+`)
)

func parseVTT(t string) []cue {
	at := func(v string) int64 {
		v = strings.ReplaceAll(v, ",", ".")
		var ms float64
		for _, p := range strings.Split(v, ":") {
			x, _ := strconv.ParseFloat(p, 64)
			ms = ms*60 + x
		}
		return int64(ms*1000 + 0.5)
	}
	var out []cue
	for _, block := range strings.Split(strings.ReplaceAll(t, "\r\n", "\n"), "\n\n") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		for i, l := range lines {
			m := vttTime.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			c := cue{start: at(m[1]), end: at(m[2]), text: strings.TrimSpace(strings.Join(lines[i+1:], " "))}
			if v := vttVoice.FindStringSubmatch(c.text); v != nil {
				c.speaker = strings.TrimSpace(v[1])
				c.text = c.text[len(v[0]):]
			} else if v := vttName.FindStringSubmatch(c.text); v != nil {
				c.speaker = v[1]
				c.text = c.text[len(v[0]):]
			}
			if c.text = strings.TrimSpace(vttTag.ReplaceAllString(c.text, "")); c.text != "" {
				out = append(out, c)
			}
			break
		}
	}
	return out
}
