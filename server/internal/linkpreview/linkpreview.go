// Package linkpreview reads the title and the icon of a web page a message
// links to, so that the apps can show them. The server fetches them, not the
// apps: a page then sees one visit from the server and nothing of the user's
// devices. guard.go keeps the server away from everything that is not on the
// public internet.
package linkpreview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxPage = 768 << 10
	maxIcon = 200 << 10
	// How long an answer is kept: a page seldom changes its title.
	keepGood = 14 * 24 * time.Hour
	keepBad  = 6 * time.Hour
	maxFiles = 2000
	maxURL   = 2048
	// SettingKey holds "off" when the user turned previews off.
	SettingKey = "link_previews"
)

// Errors of Get.
var (
	ErrOff  = errors.New("linkpreview: turned off")
	ErrNone = errors.New("linkpreview: this link has no preview")
)

// Preview is what a link shows.
type Preview struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Site        string `json:"site"`
	Description string `json:"description,omitempty"`
	// Icon is the server path of the site's icon.
	Icon string `json:"icon,omitempty"`
}

type entry struct {
	Preview  Preview   `json:"preview"`
	IconData []byte    `json:"iconData,omitempty"`
	IconType string    `json:"iconType,omitempty"`
	At       time.Time `json:"at"`
}

func (e *entry) fresh(now time.Time) bool {
	keep := keepGood
	if e.Preview.Title == "" {
		keep = keepBad
	}
	return now.Sub(e.At) < keep
}

// Settings is the part of the store the service needs.
type Settings interface {
	Setting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Service fetches and keeps previews.
type Service struct {
	Settings Settings
	// Dir keeps the answers ("" = memory only).
	Dir string
	Log *slog.Logger
	// Public reports whether a link may be opened without the user: one that a
	// fooled bot made can carry words out.
	Public func(ctx context.Context, link string) bool

	g      *guard
	client *http.Client
	now    func() time.Time
	slots  chan struct{}

	mu      sync.Mutex
	mem     map[string]*entry
	flights map[string]chan struct{}
	written int
}

// New makes the service.
func New(settings Settings, dir string, public func(ctx context.Context, link string) bool, log *slog.Logger) *Service {
	return newService(settings, dir, public, log, &guard{allow: allowAddr, ports: map[string]bool{"80": true, "443": true}})
}

func newService(settings Settings, dir string, public func(ctx context.Context, link string) bool, log *slog.Logger, g *guard) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{Settings: settings, Dir: dir, Public: public, Log: log, g: g, client: g.client(), now: time.Now,
		slots: make(chan struct{}, 4), mem: map[string]*entry{}, flights: map[string]chan struct{}{}}
}

// Enabled reports whether previews are on. They are unless turned off, or
// when that cannot be read: a link must not be opened against the user's word.
func (s *Service) Enabled(ctx context.Context) bool {
	v, err := s.Settings.Setting(ctx, SettingKey)
	return err == nil && v != "off"
}

// SetEnabled turns previews on or off. Off also forgets what was fetched.
func (s *Service) SetEnabled(ctx context.Context, on bool) error {
	v := "off"
	if on {
		v = "on"
	}
	if err := s.Settings.SetSetting(ctx, SettingKey, v); err != nil {
		return err
	}
	if !on {
		s.mu.Lock()
		s.mem = map[string]*entry{}
		s.mu.Unlock()
		if s.Dir != "" {
			_ = os.RemoveAll(s.Dir)
		}
	}
	return nil
}

func key(u string) string {
	h := sha256.Sum256([]byte(u))
	return hex.EncodeToString(h[:16])
}

var keyShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

// normalize checks a link and drops the part that only the browser reads.
func (s *Service) normalize(raw string) (*url.URL, error) {
	if len(raw) > maxURL {
		return nil, ErrNone
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, ErrNone
	}
	u.Fragment, u.RawFragment = "", ""
	if s.g.checkURL(u) != nil || Sensitive(u) {
		return nil, ErrNone
	}
	return u, nil
}

// Get returns the preview of a link: ErrOff, ErrNone, or the context's error.
func (s *Service) Get(ctx context.Context, raw string) (Preview, error) {
	if !s.Enabled(ctx) {
		return Preview{}, ErrOff
	}
	u, err := s.normalize(raw)
	if err != nil {
		return Preview{}, err
	}
	k := key(u.String())
	if e := s.cached(k); e != nil {
		return e.answer()
	}
	if !s.Public(ctx, u.String()) {
		return Preview{}, ErrNone
	}
	// Several apps ask for the same link at once: one fetch. It goes on when
	// this request ends, as others may wait for it.
	s.mu.Lock()
	done := s.flights[k]
	if done == nil {
		done = make(chan struct{})
		s.flights[k] = done
		go s.load(u, k, done)
	}
	s.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return Preview{}, ctx.Err()
	}
	if e := s.cached(k); e != nil {
		return e.answer()
	}
	return Preview{}, ErrNone
}

// load fetches a link, keeps the answer and closes done.
func (s *Service) load(u *url.URL, k string, done chan struct{}) {
	defer func() {
		s.mu.Lock()
		delete(s.flights, k)
		s.mu.Unlock()
		close(done)
	}()
	s.slots <- struct{}{}
	defer func() { <-s.slots }()
	ctx := context.Background()
	if !s.Enabled(ctx) { // turned off while it waited for its turn
		return
	}
	// The limit is for the fetch alone: what a slow site gave in that time is
	// kept, else each request would open it again.
	fctx, cancel := context.WithTimeout(ctx, 2*fetchTimeout)
	defer cancel()
	e := s.fetch(fctx, u, k)
	if s.Enabled(ctx) { // turned off while it ran
		s.save(k, e)
	}
}

func (e *entry) answer() (Preview, error) {
	if e.Preview.Title == "" {
		return Preview{}, ErrNone
	}
	return e.Preview, nil
}

// Icon returns the icon of a fetched preview.
func (s *Service) Icon(k string) ([]byte, string, bool) {
	if !keyShape.MatchString(k) {
		return nil, "", false
	}
	e := s.cached(k)
	if e == nil || len(e.IconData) == 0 {
		return nil, "", false
	}
	return e.IconData, e.IconType, true
}

func (s *Service) cached(k string) *entry {
	s.mu.Lock()
	e := s.mem[k]
	s.mu.Unlock()
	if e == nil && s.Dir != "" {
		b, err := os.ReadFile(filepath.Join(s.Dir, k+".json"))
		if err != nil {
			return nil
		}
		e = &entry{}
		if json.Unmarshal(b, e) != nil {
			return nil
		}
		s.remember(k, e)
	}
	if e == nil || !e.fresh(s.now()) {
		return nil
	}
	return e
}

func (s *Service) remember(k string, e *entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.mem) >= 300 {
		for old := range s.mem { // any of them: the files hold them all
			delete(s.mem, old)
			if len(s.mem) < 200 {
				break
			}
		}
	}
	s.mem[k] = e
}

func (s *Service) save(k string, e *entry) {
	s.remember(k, e)
	if s.Dir == "" {
		return
	}
	b, err := json.Marshal(e)
	if err == nil {
		err = os.MkdirAll(s.Dir, 0o700)
	}
	if err == nil {
		tmp := filepath.Join(s.Dir, k+".tmp")
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, filepath.Join(s.Dir, k+".json"))
		}
	}
	if err != nil {
		s.Log.Warn("linkpreview: could not keep a preview", "error", err)
		return
	}
	s.mu.Lock()
	s.written++
	clean := s.written%100 == 1
	s.mu.Unlock()
	if clean {
		s.clean()
	}
}

// clean deletes answers that are out of date, and the oldest ones when there
// are too many.
func (s *Service) clean() {
	files, _ := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	type old struct {
		path string
		at   time.Time
	}
	var kept []old
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		if s.now().Sub(st.ModTime()) > keepGood {
			_ = os.Remove(f)
			continue
		}
		kept = append(kept, old{f, st.ModTime()})
	}
	if len(kept) <= maxFiles {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].at.Before(kept[j].at) })
	for _, o := range kept[:len(kept)-maxFiles] {
		_ = os.Remove(o.path)
	}
}

// fetch never fails: a page that cannot be read gives an entry without a title.
func (s *Service) fetch(ctx context.Context, u *url.URL, k string) *entry {
	e := &entry{At: s.now(), Preview: Preview{URL: u.String()}}
	body, ctype, final, _, err := s.read(ctx, u, "text/html,application/xhtml+xml", maxPage)
	if err != nil || !strings.Contains(ctype, "html") {
		return e
	}
	m := parse(toUTF8(body, ctype))
	e.Preview.Title = clean(m.title, 200)
	e.Preview.Description = clean(m.description, 300)
	if e.Preview.Site = clean(m.site, 80); e.Preview.Site == "" {
		e.Preview.Site = strings.TrimPrefix(final.Hostname(), "www.")
	}
	if e.Preview.Title == "" {
		return e
	}
	for _, href := range append(m.icons, "/favicon.ico") {
		ref, err := final.Parse(href)
		if err != nil || s.g.checkURL(ref) != nil {
			continue
		}
		data, _, _, cut, err := s.read(ctx, ref, "image/png,image/*;q=0.8", maxIcon)
		if err != nil || cut { // a cut picture is no picture
			continue
		}
		if t := iconType(data); t != "" {
			e.IconData, e.IconType, e.Preview.Icon = data, t, "/api/link-previews/"+k+"/icon"
			break
		}
	}
	return e
}

// read gets at most limit bytes; cut says that there was more.
func (s *Service) read(ctx context.Context, u *url.URL, accept string, limit int64) (body []byte, ctype string, final *url.URL, cut bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", nil, false, err
	}
	// Says that it is a program, and nothing about whose.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; LinkPreview/1.0)")
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en,*;q=0.5")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", nil, false, ErrNone
	}
	// The limit counts what comes out of the decompression.
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", nil, false, err
	}
	if cut = int64(len(body)) > limit; cut {
		body = body[:limit]
	}
	return body, strings.ToLower(resp.Header.Get("Content-Type")), resp.Request.URL, cut, nil
}

// iconType looks at the bytes, not at what the site says. SVG is left out:
// it is a document that can hold scripts and links.
func iconType(b []byte) string {
	if len(b) < 16 {
		return ""
	}
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon":
		return t
	}
	return ""
}

type meta struct {
	title, description, site string
	icons                    []string
}

func parse(page []byte) meta {
	var m meta
	var docTitle, plainDesc string
	type icon struct {
		href string
		rank int
	}
	var icons []icon
	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		switch z.Next() {
		case html.ErrorToken:
			goto done
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			attr := func(name string) string {
				for _, a := range t.Attr {
					if a.Key == name {
						return strings.TrimSpace(a.Val)
					}
				}
				return ""
			}
			switch t.DataAtom {
			case atom.Title:
				if docTitle == "" && z.Next() == html.TextToken {
					docTitle = string(z.Text())
					docTitle = html.UnescapeString(docTitle)
				}
			case atom.Meta:
				name := strings.ToLower(attr("property"))
				if name == "" {
					name = strings.ToLower(attr("name"))
				}
				v := attr("content")
				switch name {
				case "og:title":
					m.title = v
				case "twitter:title":
					if m.title == "" {
						m.title = v
					}
				case "og:site_name":
					m.site = v
				case "og:description":
					m.description = v
				case "description":
					plainDesc = v
				}
			case atom.Link:
				rel, href := " "+strings.ToLower(attr("rel"))+" ", attr("href")
				if href == "" || strings.Contains(strings.ToLower(attr("type")), "svg") || strings.HasSuffix(strings.ToLower(href), ".svg") {
					continue
				}
				switch {
				case strings.Contains(rel, " apple-touch-icon"): // drawn for a coloured tile, sharp
					icons = append(icons, icon{href, 0})
				case strings.Contains(rel, " icon "):
					icons = append(icons, icon{href, 1})
				}
			case atom.Body:
				goto done
			}
		}
	}
done:
	if m.title == "" {
		m.title = docTitle
	}
	if m.description == "" {
		m.description = plainDesc
	}
	sort.SliceStable(icons, func(i, j int) bool { return icons[i].rank < icons[j].rank })
	for _, i := range icons {
		if len(m.icons) == 3 {
			break
		}
		m.icons = append(m.icons, i.href)
	}
	return m
}

var charsetName = regexp.MustCompile(`(?i)charset\s*=\s*["']?\s*([a-z0-9_-]+)`)

// toUTF8 reads the two old Western encodings; other text that is not UTF-8
// loses its odd bytes in clean.
func toUTF8(b []byte, ctype string) []byte {
	name := ""
	if m := charsetName.FindStringSubmatch(ctype); m != nil {
		name = m[1]
	} else if m := charsetName.FindSubmatch(b[:min(len(b), 2048)]); m != nil {
		name = string(m[1])
	}
	switch strings.ToLower(name) {
	case "iso-8859-1", "latin1", "windows-1252", "iso-8859-15":
	default:
		return b
	}
	if utf8.Valid(b) {
		return b
	}
	out := make([]rune, len(b))
	for i, c := range b {
		out[i] = rune(c)
		if r, ok := cp1252[c]; ok {
			out[i] = r
		}
	}
	return []byte(string(out))
}

var cp1252 = map[byte]rune{0x80: '€', 0x84: '„', 0x85: '…', 0x91: '‘', 0x92: '’', 0x93: '“', 0x94: '”', 0x95: '•', 0x96: '–', 0x97: '—', 0x99: '™'}

// clean makes one line of text without anything that could change how the
// text around it reads (controls, direction marks).
func clean(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > max {
		s = strings.TrimRight(string(rs[:max-1]), " ") + "…"
	}
	return s
}
