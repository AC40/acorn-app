package botfile

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/skills"
	"acorn/internal/usertz"
)

const (
	SourceAcorn  = "acorn"
	SourceHermes = "hermes"
	SourceGrok   = "grok"
	SourceAnswer = "answer"
)

type Source struct {
	Kind   string `json:"kind"`
	URL    string `json:"url,omitempty"`
	Author string `json:"author,omitempty"`
}

const (
	maxAnswer = 2 << 20
	maxPage   = 4 << 20
)

var errNoBot = errors.New("no bot in the text")

func read(ctx context.Context, data []byte) (contents, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		return fromHermes(ctx, data, hermesFrom{})
	case bytes.HasPrefix(data, []byte("PK")):
		return decode(ctx, data)
	case len(data) <= maxAnswer && utf8.Valid(data) && !bytes.ContainsRune(data, 0):
		if c, err := fromAnswer(ctx, string(data)); !errors.Is(err, errNoBot) {
			return c, err
		}
	}
	return contents{}, invalid("this is not a bot file")
}

func (s *Service) OfferText(ctx context.Context, text string) (Import, error) {
	if len(text) > maxAnswer {
		return Import{}, invalid("the text is larger than %d MB", maxAnswer>>20)
	}
	c, err := fromAnswer(ctx, text)
	if errors.Is(err, errNoBot) {
		return Import{}, invalid("there is no bot in this text: copy the whole answer, with the block that starts with { and ends with }")
	}
	if err != nil {
		return Import{}, err
	}
	return s.offer(ctx, c)
}

func (s *Service) OfferLink(ctx context.Context, raw string) (Import, error) {
	u, err := address(raw)
	if err != nil {
		return Import{}, err
	}
	var c contents
	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "grok.com", "x.ai":
		c, err = s.grokBot(ctx, u)
	case "github.com":
		c, err = s.hermesRepository(ctx, u)
	default:
		return Import{}, invalid("Acorn reads a bot from a page of Grok (the marketplace, or the link of a shared bot) or from a Hermes agent on GitHub. For a bot from anywhere else, ask the bot itself")
	}
	if err != nil {
		return Import{}, err
	}
	return s.offer(ctx, c)
}

func address(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, invalid("there is no address")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, invalid("the address is not valid")
	}
	if u.Scheme != "https" {
		return nil, invalid("the address must start with https://")
	}
	return u, nil
}

var (
	grokSlug    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	grokShareID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`)
)

func (s *Service) grokBot(ctx context.Context, u *url.URL) (contents, error) {
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if id, ok := grokShare(u, p); ok {
		link := "https://grok.com/product/bot/" + id
		page, err := s.download(ctx, link, maxPage)
		if errors.Is(err, errMissing) {
			return contents{}, invalid("Grok has no shared bot at this address")
		}
		if err != nil {
			return contents{}, err
		}
		return fromGrokShare(page, link)
	}
	if len(p) != 3 || p[0] != "marketplace" || p[1] != "bots" || !grokSlug.MatchString(p[2]) {
		return contents{}, invalid("this is not the page of a bot at Grok: its address looks like grok.com/marketplace/bots/… or x.ai/bot/…")
	}
	link := "https://grok.com/marketplace/bots/" + p[2]
	page, err := s.download(ctx, link, maxPage)
	if errors.Is(err, errMissing) {
		return contents{}, invalid("the Grok marketplace has no bot at this address")
	}
	if err != nil {
		return contents{}, err
	}
	return fromGrok(page, link)
}

func grokShare(u *url.URL, p []string) (string, bool) {
	var id string
	switch host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."); {
	case host == "x.ai" && len(p) == 2 && p[0] == "bot":
		id = p[1]
	case host == "grok.com" && len(p) == 3 && p[0] == "product" && p[1] == "bot":
		id = p[2]
	}
	return id, grokShareID.MatchString(id)
}

const maxBranchParts = 8

func (s *Service) hermesRepository(ctx context.Context, u *url.URL) (contents, error) {
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) < 2 || p[0] == "" || p[1] == "" || slices.Contains(p, "..") || len(p) > 2 && (p[2] != "tree" || len(p) < 4) {
		return contents{}, invalid("this is not the address of a repository on GitHub: it looks like github.com/name/agent")
	}
	owner, repo := p[0], strings.TrimSuffix(p[1], ".git")
	at := "https://github.com/" + owner + "/" + repo
	if len(p) == 2 {
		return s.hermesAt(ctx, owner, repo, "HEAD", hermesFrom{name: repo, url: at, repository: true})
	}
	branchAndFolder := p[3:]
	at += "/tree/" + strings.Join(branchAndFolder, "/")
	failure := errNoBranch
	for n := 1; n <= min(len(branchAndFolder), maxBranchParts); n++ {
		branch, folder := strings.Join(branchAndFolder[:n], "/"), strings.Join(branchAndFolder[n:], "/")
		c, err := s.hermesAt(ctx, owner, repo, branch, hermesFrom{name: repo, folder: folder, url: at, repository: true})
		switch {
		case errors.Is(err, errNoAgent):
			failure = err
		case !errors.Is(err, errNoBranch):
			return c, err
		}
	}
	return contents{}, failure
}

func (s *Service) hermesAt(ctx context.Context, owner, repo, ref string, from hermesFrom) (contents, error) {
	data, err := s.download(ctx, "https://codeload.github.com/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/tar.gz/"+url.PathEscape(ref), skills.MaxArchive)
	if errors.Is(err, errMissing) {
		return contents{}, errNoBranch
	}
	if err != nil {
		return contents{}, err
	}
	return fromHermes(ctx, data, from)
}

var errNoBranch = invalid("GitHub has no public repository or branch at this address")

var errMissing = fmt.Errorf("%w: there is nothing at this address", ErrInvalid)

func (s *Service) download(ctx context.Context, link string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, invalid("the address is not valid")
	}
	req.Header.Set("User-Agent", "Acorn")
	resp, err := s.deps.Web.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, invalid("%s could not be reached: %s", req.URL.Hostname(), strings.TrimPrefix(err.Error(), "linkpreview: "))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errMissing
	case resp.StatusCode != http.StatusOK:
		return nil, invalid("%s answered with an error (%d)", req.URL.Hostname(), resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, invalid("the download from %s broke off", req.URL.Hostname())
	}
	if int64(len(b)) > limit {
		return nil, invalid("what is at this address is larger than %d MB", limit>>20)
	}
	return b, nil
}

func (s *Service) zone(ctx context.Context) string {
	return usertz.Label(usertz.Location(ctx, s.deps.Store))
}

func atLocalTime(list []routine, zone string) {
	for _, r := range list {
		for _, t := range r.Triggers {
			if t.Schedule != nil && t.Schedule.Type == domain.ScheduleCron && t.Schedule.Timezone == "" {
				t.Schedule.Timezone = zone
			}
		}
	}
}

func atCron(expr, zone string) trigger {
	return trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleCron, Cron: strings.Join(strings.Fields(expr), " "), Timezone: strings.TrimSpace(zone)}}
}

func every(minutes int64) trigger {
	return trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: minutes * 60}}
}

type skillFile struct {
	path       string
	data       []byte
	executable bool
}

func foundSkills(ctx context.Context, files []skillFile, leaveOut func(name string) bool) (*skills.Found, []string) {
	if len(files) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	var err error
	for _, f := range files {
		h := &zip.FileHeader{Name: skillsFolder + "/" + f.path, Method: zip.Store}
		h.SetMode(fs.FileMode(0o644))
		if f.executable {
			h.SetMode(fs.FileMode(0o755))
		}
		w, werr := z.CreateHeader(h)
		if werr == nil {
			_, werr = w.Write(f.data)
		}
		err = errors.Join(err, werr)
	}
	if err = errors.Join(err, z.Close()); err != nil {
		return nil, []string{"Its skills cannot be read, so they are left out."}
	}
	found, err := skills.FromZipFolder(ctx, buf.Bytes(), skillsFolder)
	if err != nil {
		return nil, []string{"Its skills are left out: " + skills.Reason(err) + "."}
	}
	var notes []string
	before := len(found.Skills)
	found.Skills = slices.DeleteFunc(found.Skills, func(s skills.FoundSkill) bool { return leaveOut != nil && leaveOut(s.Name) })
	if n := before - len(found.Skills); n > 0 {
		notes = append(notes, fmt.Sprintf("%s that %s with Hermes %s left out.", count(n, "skill"), plural(n, "comes", "come"), plural(n, "is", "are")))
	}
	if len(found.Skills) == 0 && len(found.Problems) == 0 {
		return nil, notes
	}
	return &found, notes
}

func oneLine(s string, most int) string {
	return domain.Truncate(strings.Join(strings.Fields(s), " "), most)
}
