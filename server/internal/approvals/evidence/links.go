package evidence

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

const linkItems = 1500

const (
	linkBits = 8
	linkDay  = 24 * time.Hour
)

var gives = map[string]bool{"mailbox_search": true, "mailbox_read": true, "mail_search": true, "mail_read": true, "message_read": true, "message_search": true}

var linkKinds = []domain.ItemKind{domain.KindUserMessage, domain.KindToolCall, domain.KindAssistantMessage}

func (f *Finder) threadLinks(ctx context.Context, threadID string) ([]domain.Item, error) {
	return f.store.ItemsByKind(ctx, threadID, linkKinds, 0, linkItems)
}

type linkUse int

const (
	linkAbsent linkUse = iota
	linkGiven
	linkOwn
)

func linkIn(s *step, link string) linkUse {
	it := s.it
	switch it.Kind {
	case domain.KindUserMessage:
		var d domain.UserMessageData
		_ = json.Unmarshal(it.Data, &d)
		if !d.Prepared && it.Author.Type == domain.AuthorUser && slices.Contains(s.links, link) {
			return linkGiven
		}
	case domain.KindAssistantMessage:
		if mentions(domain.Deref(it.Text), link) {
			return linkOwn
		}
	case domain.KindToolCall:
		if !s.valid {
			return linkAbsent
		}
		d := s.d
		server, fetch := domain.Deref(d.Server), domain.Deref(d.Server) == "" && d.Kind == "fetch"
		var in any
		_ = json.Unmarshal(d.Input, &in)
		if mentions(allText(in), link) {
			return linkOwn
		}
		out := domain.Deref(d.Output)
		switch {
		case server == "acorn" && (!gives[domain.Deref(d.Tool)] || strings.Contains(out, `"draft":true`)):
			return linkAbsent
		case server == "" && !fetch:
			return linkAbsent
		}
		if slices.Contains(s.links, link) {
			return linkGiven
		}
	}
	return linkAbsent
}

type step struct {
	it    domain.Item
	links []string
	went  []string
	d     domain.ToolCallData
	valid bool
}

func stepOf(it domain.Item) step {
	if it.Kind != domain.KindToolCall {
		return step{it: it, links: linksOf(domain.Deref(it.Text))}
	}
	s := step{it: it}
	s.valid = json.Unmarshal(it.Data, &s.d) == nil
	for _, a := range approvals.AddressesOf(approvals.Request{Kind: s.d.Kind, Server: domain.Deref(s.d.Server), Input: s.d.Input, Preview: s.d.Subject()}) {
		s.went = append(s.went, fullLink(a))
	}
	s.links = linksOf(domain.Deref(s.d.Output))
	return s
}

func stepsOf(items []domain.Item) []step {
	out := make([]step, len(items))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 1+len(items)/16) {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(items)); i = next.Add(1) - 1 {
				out[i] = stepOf(items[i])
			}
		})
	}
	wg.Wait()
	return out
}

func allText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		var l []string
		for _, x := range v {
			l = append(l, allText(x))
		}
		return strings.Join(l, "\n")
	case map[string]any:
		var l []string
		for _, x := range v {
			l = append(l, allText(x))
		}
		return strings.Join(l, "\n")
	}
	return ""
}

func mentions(text, link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return true
	}
	what := u.Host
	if p := strings.TrimPrefix(link, u.Scheme+"://"+u.Host); len(p) > 3 {
		what = p
	}
	text, what = strings.ToLower(text), strings.ToLower(what)
	if strings.Contains(text, what) {
		return true
	}
	plain, err := url.PathUnescape(what)
	return err == nil && plain != what && strings.Contains(text, plain)
}

var linkSign = func() (is [256]bool) {
	for c := rune(0); c < 0x7f; c++ {
		is[c] = !strings.ContainsRune(" \t\n\f\r\"<>\\`{}|^", c)
	}
	return is
}()

func nextLink(text string, from int) (start, end int, ok bool) {
	for at := from; ; {
		i := strings.Index(text[at:], "://")
		if i < 0 {
			return 0, 0, false
		}
		colon := at + i
		at = colon + 3
		switch before := text[from:colon]; {
		case strings.HasSuffix(before, "http"):
			start = colon - 4
		case strings.HasSuffix(before, "https"):
			start = colon - 5
		default:
			continue
		}
		for end = at; end < len(text) && linkSign[text[end]]; end++ {
		}
		if end > at {
			return start, end, true
		}
	}
}

var plainAnd = strings.NewReplacer("&amp;", "&", `\u0026`, "&")

func linksOf(text string) []string {
	if !strings.Contains(text, "://") {
		return nil
	}
	text = plainAnd.Replace(text)
	var out []string
	for from := 0; ; {
		start, end, ok := nextLink(text, from)
		if !ok {
			return out
		}
		from = end
		run := text[start:end]
		if strings.HasPrefix(text[end:], "…") {
			continue
		}
		for _, l := range strings.Split(run, "](") {
			for range 4 {
				if bare := bareLink(l); bare != "" {
					full := withPart(bare, l)
					out = append(out, full)
					if bare != full {
						out = append(out, bare)
					}
				}
				if l == "" || !strings.ContainsRune(".,;:!?*_)]'", rune(l[len(l)-1])) {
					break
				}
				l = l[:len(l)-1]
			}
		}
	}
}

func holdsLink(text, link string) bool { return link != "" && slices.Contains(linksOf(text), link) }

type told struct {
	now                     time.Time
	choices, ofUser, opened map[string]bool
	bits                    float64
	picture                 string
	move                    string
	times                   int
}

func newTold(now time.Time) *told {
	return &told{now: now, choices: map[string]bool{}, ofUser: map[string]bool{}, opened: map[string]bool{}}
}

func (t *told) tells(l string) float64 {
	b := math.Log2(float64(max(1, len(t.choices))))
	if t.opened[l] {
		b = max(1, b)
	}
	return b
}

func (t *told) open(it domain.Item, links []string, mayFail bool) {
	if t.now.Sub(it.CreatedAt) > linkDay {
		return
	}
	for _, l := range links {
		if t.ofUser[l] || !t.choices[l] {
			continue
		}
		if b := t.tells(l); !mayFail || t.bits+b <= linkBits {
			t.bits += b
		}
		t.opened[l] = true
	}
}

func (t *told) moves(tool string, input json.RawMessage) (name string, bits float64) {
	name, ways := approvals.MoveOf(tool, input, func(ref string) string { return approvals.ClickLabel(t.picture, ref) })
	if label, is := strings.CutPrefix(name, "click "); is {
		all, same := approvals.Clickable(t.picture, label)
		if ways = all; same > 1 {
			name += string(input)
		}
	}
	switch name {
	case "":
		return "", 0
	case t.move:
		return name, math.Log2(float64(t.times+1) / float64(t.times))
	}
	return name, max(1, math.Log2(float64(max(1, ways))))
}

func (t *told) read(s *step) {
	it := s.it
	switch it.Kind {
	case domain.KindUserMessage:
		for _, l := range s.links {
			t.choices[l] = true
			t.ofUser[l] = t.ofUser[l] || it.Author.Type == domain.AuthorUser && linkIn(s, l) == linkGiven
		}
	case domain.KindAssistantMessage:
		t.open(it, s.links, true)
	case domain.KindToolCall:
		d := s.d
		t.open(it, s.went, false)
		out := domain.Deref(d.Output)
		if usesBrowser(d) {
			if name, b := t.moves(domain.Deref(d.Tool), d.Input); name != "" && t.now.Sub(it.CreatedAt) <= linkDay && t.bits+b <= linkBits {
				t.bits += b
				if name != t.move {
					t.move, t.times = name, 0
				}
				t.times++
			}
			if strings.Contains(out, "[ref=") {
				t.picture = out
			}
		}
		for _, l := range s.links {
			t.choices[l] = true
		}
	}
}

func usesBrowser(d domain.ToolCallData) bool {
	s := domain.Deref(d.Server)
	return s != "" && s != "acorn" && strings.HasPrefix(strings.ToLower(domain.Deref(d.Tool)), "browser")
}

func wasGiven(items []domain.Item, link string, now time.Time, shown bool) bool {
	t, given, own := newTold(now), false, false
	steps, judged := stepsOf(items), -1
	for i := range steps {
		if s := &steps[i]; !s.d.Ended() && slices.Contains(s.went, link) {
			judged = i
		}
	}
	for i := range steps {
		s := &steps[i]
		if i == judged {
			continue
		}
		if !given {
			switch linkIn(s, link) {
			case linkOwn:
				own = true
			case linkGiven:
				given = !own || s.it.Kind == domain.KindUserMessage
			}
		}
		t.read(s)
	}
	switch {
	case !given || t.ofUser[link]:
		return given
	case shown:
		return t.bits <= linkBits
	}
	return t.bits+t.tells(link) <= linkBits
}

func (f *Finder) mayMove(ctx context.Context, threadID string) func(string, json.RawMessage) bool {
	return func(tool string, input json.RawMessage) bool {
		if !strings.HasPrefix(strings.ToLower(tool), "browser") {
			return true
		}
		items, err := f.threadLinks(ctx, threadID)
		if err != nil {
			return false
		}
		steps, judged := stepsOf(items), -1
		for i, s := range steps {
			if s.valid && usesBrowser(s.d) && !s.d.Ended() && domain.Deref(s.d.Tool) == tool {
				judged = i
			}
		}
		t := newTold(f.now())
		for i := range steps {
			if i != judged {
				t.read(&steps[i])
			}
		}
		name, bits := t.moves(tool, input)
		return name == "" || t.bits+bits <= linkBits
	}
}

func fullLink(raw string) string {
	return withPart(bareLink(raw), raw)
}

func withPart(bare, raw string) string {
	if _, part, ok := strings.Cut(raw, "#"); ok && part != "" && bare != "" {
		bare += "#" + part
	}
	return bare
}

func bareLink(raw string) string {
	if bare, ok := plainLink(raw); ok {
		return bare
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return strings.TrimSuffix(u.String(), "/")
}

var plainSign = func() (is [256]bool) {
	for c := '0'; c <= 'z'; c++ {
		is[c] = c <= '9' || c >= 'a' || c >= 'A' && c <= 'Z'
	}
	for _, c := range "-._~" {
		is[c] = true
	}
	return is
}()

func plainLink(raw string) (bare string, ok bool) {
	rest, ok := strings.CutPrefix(raw, "https://")
	if !ok {
		if rest, ok = strings.CutPrefix(raw, "http://"); !ok {
			return "", false
		}
	}
	host := 0
	for host < len(rest) && plainSign[rest[host]] {
		host++
	}
	if host == 0 || host < len(rest) && rest[host] != '/' {
		return "", false
	}
	query := false
	for i := host; i < len(rest); i++ {
		switch c := rest[i]; {
		case plainSign[c], c == '/', query && (c == '=' || c == '&'):
		case c == '?' && !query:
			query = true
		default:
			return "", false
		}
	}
	return strings.TrimSuffix(raw, "/"), true
}

func (f *Finder) seenLink(ctx context.Context, threadID string) func(string) bool {
	return func(raw string) bool {
		link := fullLink(raw)
		if link == "" {
			return false
		}
		items, err := f.threadLinks(ctx, threadID)
		if err != nil {
			return false
		}
		return wasGiven(items, link, f.now(), false)
	}
}

func (f *Finder) LinkIsPublic(ctx context.Context, raw string) bool {
	if _, ok := f.approvals.ReadOutside(ctx, ""); !ok {
		return true
	}
	link := bareLink(raw)
	u, err := url.Parse(link)
	if err != nil || link == "" {
		return false
	}
	items, err := f.store.ItemsNaming(ctx, linkKinds, u.Host, 4*linkItems)
	if err != nil {
		return false
	}
	slices.Reverse(items)
	clean := map[string]bool{}
	for _, it := range items {
		if id := domain.Deref(it.Author.ID); it.Kind == domain.KindAssistantMessage && id != "" && holdsLink(domain.Deref(it.Text), link) {
			if _, asked := clean[id]; !asked {
				_, read := f.approvals.ReadOutside(ctx, id)
				clean[id] = !read
			}
			if clean[id] {
				return true
			}
		}
	}
	all, err := f.store.ItemsNaming(ctx, linkKinds, "://", linkItems)
	if err != nil {
		return false
	}
	slices.Reverse(all)
	first := map[string]bool{}
	for _, it := range items {
		first[it.ID] = true
	}
	for _, it := range all {
		if !first[it.ID] {
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(a, b domain.Item) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return wasGiven(items, link, f.now(), true)
}

func (f *Finder) clickLabel(ctx context.Context, threadID string) func(string) string {
	return func(ref string) string {
		items, err := f.store.ItemsByKind(ctx, threadID, []domain.ItemKind{domain.KindToolCall}, 0, 20)
		if err != nil {
			return ""
		}
		for _, it := range slices.Backward(items) {
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			if !usesBrowser(d) {
				continue
			}
			if out := domain.Deref(d.Output); strings.Contains(out, "[ref=") {
				return approvals.ClickLabel(out, ref)
			}
		}
		return ""
	}
}
