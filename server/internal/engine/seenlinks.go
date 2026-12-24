package engine

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// An address can carry words out: "/entry/studio/4471" looks like any page.
// What tells the two apart is where the address comes from. One that stands
// in a page, a mail or a message of the user was complete before the bot
// knew anything; one that the bot put together can hold what it knows.

// linkItems is how many of the last messages and steps are looked at.
const linkItems = 1500

// linkBits is how much the choice of links may tell in a day. Forty links are
// a table, in one mail or in forty, of one site or of many: which of them is
// opened is a message of five bits to whoever wrote them, and the second time
// is a second message. A link that is the only one tells nothing.
const (
	linkBits = 8
	linkDay  = 24 * time.Hour
)

// gives lists Acorn's own tools whose results are texts of others. The other
// ones can hand the bot its own words back, and so do calendars and notes.
var gives = map[string]bool{"mailbox_search": true, "mailbox_read": true, "mail_search": true, "mail_read": true, "mail_list": true, "messages_read": true}

// What an item does with an address.
const (
	linkAbsent = iota
	linkGiven  // the address came to the bot in it
	linkOwn    // the bot wrote it
)

func linkIn(it domain.Item, link string) int {
	switch it.Kind {
	case domain.KindUserMessage:
		var d domain.UserMessageData
		_ = json.Unmarshal(it.Data, &d)
		if !d.Prepared && it.Author.Type == domain.AuthorUser && holdsLink(domain.Deref(it.Text), link) {
			return linkGiven
		}
	case domain.KindAssistantMessage:
		if mentions(domain.Deref(it.Text), link) {
			return linkOwn
		}
	case domain.KindToolCall:
		var d domain.ToolCallData
		if json.Unmarshal(it.Data, &d) != nil {
			return linkAbsent
		}
		server, fetch := domain.Deref(d.Server), domain.Deref(d.Server) == "" && d.Kind == "fetch"
		var in any
		_ = json.Unmarshal(d.Input, &in)
		if mentions(allText(in), link) {
			return linkOwn // the result can repeat it
		}
		out := domain.Deref(d.Output)
		switch {
		case server == "acorn" && (!gives[domain.Deref(d.Tool)] || strings.Contains(out, `"draft":true`)):
			return linkAbsent
		case server == "" && !fetch:
			return linkAbsent // a command can print what the bot has written
		}
		if holdsLink(out, link) {
			return linkGiven
		}
	}
	return linkAbsent
}

// allText joins the strings of a JSON value.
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

// mentions reports whether the bot wrote an address, or what is behind its
// host, in any spelling.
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

// aLink is a run of signs that can be an address.
var aLink = regexp.MustCompile("https?://[^\\s\"<>\\\\`{}|^\\x{7f}-\\x{10ffff}]+")

var plainAnd = strings.NewReplacer("&amp;", "&", `\u0026`, "&")

// linksOf lists the different addresses in a text. What is given, what is a
// choice and what was opened is all read here: two readers would differ
// somewhere. When signs at the end can belong to the address or to the
// sentence, it is there both ways, and each way is a choice.
func linksOf(text string) []string {
	if !strings.Contains(text, "://") {
		return nil
	}
	text = plainAnd.Replace(text)
	var out []string
	for _, at := range aLink.FindAllStringIndex(text, -1) {
		run := text[at[0]:at[1]]
		if strings.HasPrefix(text[at[1]:], "…") {
			continue // only its start is shown
		}
		// [https://a.example](https://a.example)
		for _, l := range strings.Split(run, "](") {
			for range 4 {
				if a := fullLink(l); a != "" {
					out = append(out, a)
					if b := bareLink(l); b != a {
						out = append(out, b)
					}
				}
				if l == "" || !strings.ContainsRune(".,;:!?*_)]'", rune(l[len(l)-1])) {
					break
				}
				l = l[:len(l)-1]
			}
		}
	}
	return out
}

func holdsLink(text, link string) bool { return link != "" && slices.Contains(linksOf(text), link) }

// told counts what the pages, and those who write to the bot, learn from what
// it opens, clicks and presses: all of it is one budget (linkBits).
type told struct {
	now                     time.Time
	choices, ofUser, opened map[string]bool
	bits                    float64
	picture                 string // the last one of a page
	move                    string // the last one, made so many times
	times                   int
}

func newTold(now time.Time) *told {
	return &told{now: now, choices: map[string]bool{}, ofUser: map[string]bool{}, opened: map[string]bool{}}
}

// tells is what opening an address tells. Which one it is tells something,
// and that it is opened again does, too.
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
			continue // the words of the user, or it was checked
		}
		// A preview that would have told too much was not made.
		if b := t.tells(l); !mayFail || t.bits+b <= linkBits {
			t.bits += b
		}
		t.opened[l] = true
	}
}

// moves is what a step through a page tells. A step that is made again tells
// only how often: nine times "page down" is one long page.
func (t *told) moves(tool string, input json.RawMessage) (name string, bits float64) {
	name, ways := approvals.MoveOf(tool, input, func(ref string) string { return approvals.ClickLabel(t.picture, ref) })
	if label, is := strings.CutPrefix(name, "click "); is {
		all, same := approvals.Clickable(t.picture, label)
		if ways = all; same > 1 {
			name += string(input) // which of them it is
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

// read goes on with the next message or step.
func (t *told) read(it domain.Item) {
	switch it.Kind {
	case domain.KindUserMessage:
		for _, l := range linksOf(domain.Deref(it.Text)) {
			t.choices[l] = true
			t.ofUser[l] = t.ofUser[l] || it.Author.Type == domain.AuthorUser && linkIn(it, l) == linkGiven
		}
	case domain.KindAssistantMessage:
		t.open(it, linksOf(domain.Deref(it.Text)), true)
	case domain.KindToolCall:
		d, went := wentTo(it)
		t.open(it, went, false)
		out := domain.Deref(d.Output)
		if usesBrowser(d) {
			// A step that would have told too much was checked.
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
		for _, l := range linksOf(out) {
			t.choices[l] = true
		}
	}
}

func usesBrowser(d domain.ToolCallData) bool {
	s := domain.Deref(d.Server)
	return s != "" && s != "acorn" && strings.HasPrefix(strings.ToLower(domain.Deref(d.Tool)), "browser")
}

func isOver(d domain.ToolCallData) bool { return d.Status == "completed" || d.Status == "failed" }

// wasGiven reports whether a bot may open an address because it was given to
// it: before the bot wrote it itself, and not as one choice too many out of
// all that it was given. items go from old to new. shown: the address stands
// in a message among them already, and that is why it is opened.
func wasGiven(items []domain.Item, link string, now time.Time, shown bool) bool {
	t, given, own := newTold(now), false, false
	// The call that is judged is in the thread already: once it does not count.
	judged := -1
	for i, it := range items {
		if d, went := wentTo(it); !isOver(d) && slices.Contains(went, link) {
			judged = i
		}
	}
	for i, it := range items {
		if i == judged {
			continue
		}
		if !given {
			switch linkIn(it, link) {
			case linkOwn:
				own = true
			case linkGiven:
				given = !own || it.Kind == domain.KindUserMessage
			}
		}
		t.read(it)
	}
	switch {
	case !given || t.ofUser[link]:
		return given
	case shown:
		return t.bits <= linkBits
	}
	return t.bits+t.tells(link) <= linkBits
}

// mayMove makes approvals.TurnInfo.Move for a thread.
func (e *Engine) mayMove(ctx context.Context, threadID string) func(string, json.RawMessage) bool {
	return func(tool string, input json.RawMessage) bool {
		if !strings.HasPrefix(strings.ToLower(tool), "browser") {
			return true
		}
		items, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindUserMessage, domain.KindToolCall, domain.KindAssistantMessage}, 0, linkItems)
		if err != nil {
			return false
		}
		judged := -1
		for i, it := range items {
			var d domain.ToolCallData
			if it.Kind == domain.KindToolCall && json.Unmarshal(it.Data, &d) == nil && usesBrowser(d) && !isOver(d) && domain.Deref(d.Tool) == tool {
				judged = i
			}
		}
		t := newTold(e.cfg.Now())
		for i, it := range items {
			if i != judged {
				t.read(it)
			}
		}
		name, bits := t.moves(tool, input)
		return name == "" || t.bits+bits <= linkBits
	}
}

// wentTo lists the addresses that a tool call opened.
func wentTo(it domain.Item) (d domain.ToolCallData, links []string) {
	if it.Kind != domain.KindToolCall {
		return d, nil
	}
	_ = json.Unmarshal(it.Data, &d)
	for _, a := range approvals.AddressesOf(approvals.Request{Kind: d.Kind, Server: domain.Deref(d.Server), Input: d.Input, Preview: previewOf(d)}) {
		links = append(links, fullLink(a))
	}
	return d, links
}

// fullLink is an address in one spelling. A page in a browser can read what is
// behind the #.
func fullLink(raw string) string {
	bare := bareLink(raw)
	if _, part, ok := strings.Cut(raw, "#"); ok && part != "" && bare != "" {
		bare += "#" + part
	}
	return bare
}

// bareLink is an address without what never reaches the server and without a
// last slash.
func bareLink(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return strings.TrimSuffix(u.String(), "/")
}

// seenLink makes approvals.TurnInfo.Seen for a thread.
func (e *Engine) seenLink(ctx context.Context, threadID string) func(string) bool {
	return func(raw string) bool {
		link := fullLink(raw)
		if link == "" {
			return false
		}
		items, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindUserMessage, domain.KindToolCall, domain.KindAssistantMessage}, 0, linkItems)
		if err != nil {
			return false
		}
		return wasGiven(items, link, e.cfg.Now(), false)
	}
}

// LinkIsPublic reports whether the server may open a link by itself to show a
// preview: not when a bot that has read text of others made the address up.
func (e *Engine) LinkIsPublic(ctx context.Context, raw string) bool {
	if e.Approvals == nil {
		return true
	}
	if _, ok := e.Approvals.ReadOutside(ctx, ""); !ok {
		return true
	}
	link := bareLink(raw)
	u, err := url.Parse(link)
	if err != nil || link == "" {
		return false
	}
	items, err := e.Store.ItemsNaming(ctx, []string{domain.KindUserMessage, domain.KindToolCall, domain.KindAssistantMessage}, u.Host, 4*linkItems)
	if err != nil {
		return false
	}
	slices.Reverse(items) // from old to new
	// The words of a bot that never read text of others give an address, too.
	clean := map[string]bool{}
	for _, it := range items {
		if id := domain.Deref(it.Author.ID); it.Kind == domain.KindAssistantMessage && id != "" && holdsLink(domain.Deref(it.Text), link) {
			if _, asked := clean[id]; !asked {
				_, read := e.Approvals.ReadOutside(ctx, id)
				clean[id] = !read
			}
			if clean[id] {
				return true
			}
		}
	}
	// The message with the link is the reason for the preview. What counts is
	// whether the address was given before.
	all, err := e.Store.ItemsNaming(ctx, []string{domain.KindUserMessage, domain.KindToolCall, domain.KindAssistantMessage}, "://", linkItems)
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
	return wasGiven(items, link, e.cfg.Now(), true)
}

// clickLabel makes approvals.TurnInfo.Label for a thread: what the last
// picture of a page says about the thing with a mark.
func (e *Engine) clickLabel(ctx context.Context, threadID string) func(string) string {
	return func(ref string) string {
		items, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindToolCall}, 0, 20)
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
