// Package pages keeps the pages of bots: Markdown or HTML documents a bot
// writes and keeps up to date. Each change makes a new version (the last
// store.PageVersionsKept are kept); a change a bot makes in a turn shows in
// its thread as a page card (one per page and turn).
package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// Limits.
const (
	MaxContent  = 512 << 10 // bytes of content
	MaxTitle    = 200       // characters
	MaxName     = 64
	MaxPerBot   = 200
	MaxEdits    = 50
	excerptRune = 280
)

// InvalidError says what is wrong with an input.
type InvalidError struct {
	Message string // for people and bots
	ForBot  string // which of its tools helps a bot; people do not have them
}

// Error is the text for a bot.
func (e *InvalidError) Error() string {
	if e.ForBot == "" {
		return e.Message
	}
	return e.Message + " (" + e.ForBot + ")"
}

func invalid(format string, a ...any) *InvalidError {
	return &InvalidError{Message: fmt.Sprintf(format, a...)}
}

func (e *InvalidError) forBot(text string) *InvalidError {
	e.ForBot = text
	return e
}

// inRow says which of many rows an error is about.
func inRow(n int, err error) error {
	if bad, ok := errors.AsType[*InvalidError](err); ok {
		return invalid("row %d: %s", n, bad.Message).forBot(bad.ForBot)
	}
	return err
}

// Service changes pages and tells clients.
type Service struct {
	Store  *store.Store
	Bus    events.Publisher
	Writer *threads.Writer
	log    *slog.Logger

	// dataMu puts changes of page data and their events in one order.
	dataMu  sync.Mutex
	runners map[string]ActionRunner
	poke    chan struct{} // wakes FollowActions
}

// New returns a service. runners are what its buttons can do, by the kind of
// button.
func New(s *store.Store, bus events.Publisher, w *threads.Writer, runners map[string]ActionRunner, log *slog.Logger) *Service {
	return &Service{Store: s, Bus: bus, Writer: w, log: log, runners: runners, poke: make(chan struct{}, 1)}
}

var nameRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidName reports whether name is lowercase letters, digits and single
// hyphens, at most MaxName characters.
func ValidName(name string) bool { return len(name) <= MaxName && nameRe.MatchString(name) }

// NameFrom makes a page name from a title ("Open deals" → "open-deals").
func NameFrom(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
		if b.Len() >= MaxName {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func checkTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "", invalid("a page needs a title")
	}
	if utf8.RuneCountInString(title) > MaxTitle {
		return "", invalid("the title is longer than %d characters", MaxTitle)
	}
	return title, nil
}

func checkFormat(f string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "markdown", "md", "":
		return domain.PageMarkdown, nil
	case "html":
		return domain.PageHTML, nil
	}
	return "", invalid(`format must be "markdown" or "html"`)
}

func checkContent(c string) error {
	if len(c) > MaxContent {
		return invalid("the content is %d KB; a page holds at most %d KB", len(c)>>10, MaxContent>>10)
	}
	if !utf8.ValidString(c) {
		return invalid("the content is not valid UTF-8 text")
	}
	return nil
}

// WriteInput creates or replaces a page.
type WriteInput struct {
	BotID, Name, Title, Format, Content string
	TurnID                              string // the bot's turn ("" = no card)
	ThreadID                            string // where the card goes ("" = the bot's own thread)
}

// Write creates the bot's page called Name, or replaces its title, format
// and content. It returns the page and whether it was created.
func (s *Service) Write(ctx context.Context, in WriteInput) (domain.Page, bool, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = NameFrom(in.Title)
	}
	if !ValidName(name) {
		return domain.Page{}, false, invalid("the name %q is not valid: use lowercase letters, digits and hyphens, like \"open-deals\" (at most %d characters)", name, MaxName)
	}
	title, err := checkTitle(in.Title)
	if err != nil {
		return domain.Page{}, false, err
	}
	format, err := checkFormat(in.Format)
	if err != nil {
		return domain.Page{}, false, err
	}
	if err := checkContent(in.Content); err != nil {
		return domain.Page{}, false, err
	}
	for range 3 {
		cur, err := s.Store.PageByName(ctx, in.BotID, name)
		now := domain.Now()
		content := in.Content
		var p domain.Page
		created := false
		switch {
		case errors.Is(err, store.ErrNotFound):
			n, err := s.Store.CountPages(ctx, in.BotID)
			if err != nil {
				return p, false, err
			}
			if n >= MaxPerBot {
				return p, false, invalid("you already have %d pages; delete one first (page_delete)", n)
			}
			p = domain.Page{ID: domain.NewID(), BotID: in.BotID, Name: name, Version: 1, CreatedAt: now}
			created = true
		case err != nil:
			return p, false, err
		default:
			p = cur
			p.Version++
		}
		p.Title, p.Format, p.Content, p.UpdatedAt, p.UpdatedBy = title, format, &content, now, "bot"
		if err := s.Store.SavePage(ctx, p, "write", nil); errors.Is(err, store.ErrConflict) {
			continue // someone else wrote it at the same moment: read again
		} else if err != nil {
			return p, false, err
		}
		action := "updated"
		if created {
			action = "created"
		}
		return s.changed(ctx, p, action, in.TurnID, in.ThreadID), created, nil
	}
	return domain.Page{}, false, errors.New("the page changed while it was written; try again")
}

// Edit replaces one piece of text (Find must occur exactly once).
type Edit struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

// UpdateInput changes part of a page.
type UpdateInput struct {
	BotID, Name string
	Title       string // "" = keep
	Edits       []Edit
	// Section is the heading (Markdown) or element id (HTML) whose content
	// SectionContent replaces.
	Section        string
	SectionContent *string
	TurnID         string
	ThreadID       string // where the card goes ("" = the bot's own thread)
}

// Apply returns p with the changes of in, without storing it (the approval
// card shows the result before it is written).
func Apply(p domain.Page, in UpdateInput) (domain.Page, error) {
	if len(in.Edits) == 0 && in.Section == "" && strings.TrimSpace(in.Title) == "" {
		return p, invalid("nothing to change: give edits, a section with content, or a title")
	}
	if in.Section != "" && in.SectionContent == nil {
		return p, invalid("give the new content of the section")
	}
	if len(in.Edits) > MaxEdits {
		return p, invalid("at most %d edits at a time", MaxEdits)
	}
	var err error
	content := domain.Deref(p.Content)
	for i, e := range in.Edits {
		if e.Find == "" {
			return p, invalid("edit %d has no text to find", i+1)
		}
		switch n := strings.Count(content, e.Find); n {
		case 1:
			content = strings.Replace(content, e.Find, e.Replace, 1)
		case 0:
			return p, invalid("edit %d: the text to find is not on the page (page_read shows the page as it is now)", i+1)
		default:
			return p, invalid("edit %d: the text to find occurs %d times; give more of the text around it so it occurs once", i+1, n)
		}
	}
	if in.Section != "" {
		if p.Format == domain.PageHTML {
			content, err = ReplaceHTMLSection(content, in.Section, *in.SectionContent)
		} else {
			content, err = ReplaceMarkdownSection(content, in.Section, *in.SectionContent)
		}
		if err != nil {
			return p, err
		}
	}
	if t := strings.TrimSpace(in.Title); t != "" {
		if p.Title, err = checkTitle(t); err != nil {
			return p, err
		}
	}
	if err := checkContent(content); err != nil {
		return p, err
	}
	p.Content = &content
	return p, nil
}

// Update applies edits, a section replacement and a new title to a page,
// all or nothing.
func (s *Service) Update(ctx context.Context, in UpdateInput) (domain.Page, error) {
	for range 3 {
		p, err := s.Store.PageByName(ctx, in.BotID, in.Name)
		if errors.Is(err, store.ErrNotFound) {
			return p, invalid("you have no page named %q (page_list shows your pages; page_write makes one)", in.Name)
		}
		if err != nil {
			return p, err
		}
		if p, err = Apply(p, in); err != nil {
			return p, err
		}
		p.Version++
		p.UpdatedAt, p.UpdatedBy = domain.Now(), "bot"
		if err := s.Store.SavePage(ctx, p, "update", nil); errors.Is(err, store.ErrConflict) {
			continue
		} else if err != nil {
			return p, err
		}
		return s.changed(ctx, p, "updated", in.TurnID, in.ThreadID), nil
	}
	return domain.Page{}, errors.New("the page changed while it was updated; try again")
}

// Restore makes a kept version the current one again (as a new version).
func (s *Service) Restore(ctx context.Context, pageID string, version int) (domain.Page, error) {
	for range 3 {
		p, err := s.Store.Page(ctx, pageID)
		if err != nil {
			return p, err
		}
		old, err := s.Store.PageVersion(ctx, pageID, version)
		if err != nil {
			return p, err
		}
		p.Version++
		p.Title, p.Format, p.Content, p.UpdatedAt, p.UpdatedBy = old.Title, old.Format, old.Content, domain.Now(), "user"
		if err := s.Store.SavePage(ctx, p, "restore", &version); errors.Is(err, store.ErrConflict) {
			continue
		} else if err != nil {
			return p, err
		}
		return s.changed(ctx, p, "", "", ""), nil
	}
	return domain.Page{}, errors.New("the page changed while it was restored; try again")
}

// Delete removes a page with its history. Its cards stay in the thread and
// show it as deleted.
func (s *Service) Delete(ctx context.Context, p domain.Page) error {
	if err := s.Store.DeletePage(ctx, p.ID); err != nil {
		return err
	}
	s.Bus.Publish(events.TypePageDeleted, map[string]string{"id": p.ID, "botId": p.BotID, "name": p.Name})
	return nil
}

// changed fills the excerpt, publishes page.updated and puts a card into
// the thread of the turn (only for a change in a turn; action "" = no
// card). threadID "" is the bot's own thread; in a group, the group's.
func (s *Service) changed(ctx context.Context, p domain.Page, action, turnID, threadID string) domain.Page {
	p.Excerpt = Excerpt(p.Title, p.Format, domain.Deref(p.Content))
	p.Size = len(domain.Deref(p.Content))
	summary := Summary(p)
	s.Bus.Publish(events.TypePageUpdated, summary)
	if action != "" && turnID != "" {
		s.card(ctx, summary, action, turnID, threadID)
	}
	return p
}

// card puts a page card into the thread (the bot's own when threadID is
// ""), or brings the card of the same turn up to date. The page is stored
// already, so a card that cannot be written is only logged.
func (s *Service) card(ctx context.Context, p domain.Page, action, turnID, threadID string) {
	if err := s.putCard(ctx, p, action, turnID, threadID); err != nil {
		s.log.Error("pages: card", "page", p.ID, "err", err)
	}
}

func (s *Service) putCard(ctx context.Context, p domain.Page, action, turnID, threadID string) error {
	bot, err := s.Store.Bot(ctx, p.BotID)
	if err != nil {
		return err
	}
	if threadID != "" {
		bot.ThreadID = threadID
	}
	data := domain.PageCardData{PageID: p.ID, Name: p.Name, Title: p.Title, Format: p.Format, Version: p.Version,
		Action: action, Excerpt: p.Excerpt}
	it, err := s.Store.LatestPageCard(ctx, bot.ThreadID, turnID, p.ID)
	if errors.Is(err, store.ErrNotFound) {
		return s.Writer.Create(ctx, &domain.Item{ThreadID: bot.ThreadID, TurnID: domain.StrPtr(turnID), Kind: domain.KindPage,
			Author: threads.BotAuthor(bot), Status: domain.ItemDone, Text: domain.StrPtr(p.Title), Data: domain.MustJSON(data)})
	}
	if err != nil {
		return err
	}
	var old domain.PageCardData
	if err := json.Unmarshal(it.Data, &old); err != nil {
		return err
	}
	if old.Action == "created" {
		data.Action = "created"
	}
	it.Data = domain.MustJSON(data)
	it.Text = domain.StrPtr(p.Title)
	return s.Writer.Update(ctx, &it)
}

// Summary is a page without its content.
func Summary(p domain.Page) domain.Page {
	if p.Excerpt == "" && p.Content != nil {
		p.Excerpt = Excerpt(p.Title, p.Format, *p.Content)
	}
	if p.Content != nil {
		p.Size = len(*p.Content)
	}
	p.Content = nil
	return p
}

// --- excerpts ---

var (
	reScript   = regexp.MustCompile(`(?is)<(script|style|head|template|svg)\b.*?</(script|style|head|template|svg)\s*>`)
	reComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	reBreak    = regexp.MustCompile(`(?i)<(br|/p|/div|/h[1-6]|/li|/tr|/td|/th|/section|/header|/table)\b[^>]*>`)
	reTag      = regexp.MustCompile(`(?s)<[^>]*>`)
	reMdImage  = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reMdLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reMdMarks  = regexp.MustCompile("(\\*\\*|__|\\*|`|~~)")
	reMdPrefix = regexp.MustCompile(`^\s{0,3}(#{1,6}\s+|>\s?|[-*+]\s+(\[[ xX]\]\s+)?|\d+[.)]\s+)`)
	reTableSep = regexp.MustCompile(`^\s*\|?\s*:?-{2,}`)
)

// Excerpt is the start of a page as plain text: up to three lines, at most
// about 280 characters. A first line that only repeats the title is left out.
func Excerpt(title, format, content string) string {
	var lines []string
	if format == domain.PageHTML {
		t := reComment.ReplaceAllString(content, " ")
		t = reScript.ReplaceAllString(t, " ")
		t = reBreak.ReplaceAllString(t, "\n")
		t = html.UnescapeString(reTag.ReplaceAllString(t, " "))
		for _, l := range strings.Split(t, "\n") {
			if l = strings.Join(strings.Fields(l), " "); l != "" {
				lines = append(lines, l)
			}
		}
	} else {
		var code fence
		for _, l := range strings.Split(content, "\n") {
			tl := strings.TrimSpace(l)
			if code.next(l) != textLine || tl == "" || reTableSep.MatchString(tl) && strings.Trim(tl, "|-: ") == "" {
				continue
			}
			if strings.HasPrefix(tl, "|") {
				cells := strings.Split(strings.Trim(tl, "|"), "|")
				for i := range cells {
					cells[i] = strings.TrimSpace(cells[i])
				}
				tl = strings.Join(cells, " · ")
			}
			tl = reMdPrefix.ReplaceAllString(tl, "")
			tl = reMdImage.ReplaceAllString(tl, "$1")
			tl = reMdLink.ReplaceAllString(tl, "$1")
			tl = reMdMarks.ReplaceAllString(tl, "")
			if tl = strings.TrimSpace(tl); tl != "" && tl != "---" && tl != "***" {
				lines = append(lines, tl)
			}
		}
	}
	if len(lines) > 0 && title != "" && strings.EqualFold(lines[0], strings.TrimSpace(title)) {
		lines = lines[1:]
	}
	if len(lines) > 3 {
		lines = lines[:3]
	}
	out := strings.Join(lines, "\n")
	if utf8.RuneCountInString(out) > excerptRune {
		r := []rune(out)
		out = strings.TrimSpace(string(r[:excerptRune])) + "…"
	}
	return out
}

// --- sections ---

var reHeading = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)\s*#*\s*$`)

func headingKey(s string) string {
	s = reMdMarks.ReplaceAllString(s, "")
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimLeft(strings.TrimSpace(s), "#")), " "))
}

// ReplaceMarkdownSection replaces what is under the heading whose text is
// heading (case and # marks do not matter), up to the next heading of the
// same or a higher level. The heading line itself stays.
func ReplaceMarkdownSection(content, heading, body string) (string, error) {
	want := headingKey(heading)
	lines := strings.Split(content, "\n")
	start, level := -1, 0
	var code fence
	for i, l := range lines {
		if code.next(l) != textLine {
			continue
		}
		m := reHeading.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if start >= 0 {
			if len(m[1]) <= level {
				return joinSection(lines[:start+1], body, lines[i:]), nil
			}
			continue
		}
		if headingKey(m[2]) == want {
			start, level = i, len(m[1])
		}
	}
	if start < 0 {
		return "", invalid("there is no heading %q on the page", strings.TrimSpace(heading))
	}
	return joinSection(lines[:start+1], body, nil), nil
}

func joinSection(head []string, body string, tail []string) string {
	body = strings.Trim(body, "\n")
	// A body that repeats the heading line: keep one.
	if bl, _, _ := strings.Cut(body, "\n"); len(head) > 0 && headingKey(bl) == headingKey(head[len(head)-1]) && reHeading.MatchString(bl) {
		head = head[:len(head)-1]
	}
	parts := append([]string{}, head...)
	if body != "" {
		if len(head) > 0 {
			parts = append(parts, "")
		}
		parts = append(parts, body)
	}
	if len(tail) > 0 {
		parts = append(parts, "")
		parts = append(parts, tail...)
	}
	return strings.Join(parts, "\n")
}

var reOpenTag = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\b[^>]*>`)

// ReplaceHTMLSection replaces the inner HTML of the element whose id is id.
func ReplaceHTMLSection(content, id, inner string) (string, error) {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	idRe := regexp.MustCompile(`(?i)\sid\s*=\s*("` + regexp.QuoteMeta(id) + `"|'` + regexp.QuoteMeta(id) + `'|` + regexp.QuoteMeta(id) + `[\s>/])`)
	for _, loc := range reOpenTag.FindAllStringSubmatchIndex(content, -1) {
		tag := content[loc[0]:loc[1]]
		if !idRe.MatchString(tag) {
			continue
		}
		name := strings.ToLower(content[loc[2]:loc[3]])
		end, ok := closingTag(content, loc[1], name)
		if !ok {
			return "", invalid("the element with id %q has no closing </%s>", id, name)
		}
		return content[:loc[1]] + inner + content[end:], nil
	}
	return "", invalid("there is no element with id %q on the page", id)
}

// closingTag finds the start of the </name> that closes an element whose
// start tag ends at from, counting nested elements of the same name.
func closingTag(s string, from int, name string) (int, bool) {
	re := regexp.MustCompile(`(?i)<(/?)` + regexp.QuoteMeta(name) + `\b[^>]*>`)
	depth := 1
	for _, m := range re.FindAllStringSubmatchIndex(s[from:], -1) {
		if s[from+m[2]:from+m[3]] == "/" {
			depth--
			if depth == 0 {
				return from + m[0], true
			}
		} else if !strings.HasSuffix(s[from+m[0]:from+m[1]], "/>") {
			depth++
		}
	}
	return 0, false
}
