package evidence

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

const linkItems = 1500

var gives = map[string]bool{"mailbox_search": true, "mailbox_read": true, "message_read": true, "message_search": true}

var linkKinds = []domain.ItemKind{domain.KindUserMessage, domain.KindToolCall, domain.KindAssistantMessage}

type linkUse int

const (
	linkAbsent linkUse = iota
	linkGiven
	linkOwn
)

func linkIn(it domain.Item, link string) linkUse {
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
		if !d.Ended() && opens(d, link) {
			return linkAbsent
		}
		var in any
		_ = json.Unmarshal(d.Input, &in)
		if mentions(allText(in), link) {
			return linkOwn
		}
		server, out := domain.Deref(d.Server), domain.Deref(d.Output)
		switch {
		case server == "acorn" && (!gives[domain.Deref(d.Tool)] || strings.Contains(out, `"draft":true`)):
			return linkAbsent
		case server == "" && d.Kind != "fetch":
			return linkAbsent
		}
		if holdsLink(out, link) {
			return linkGiven
		}
	}
	return linkAbsent
}

func opens(d domain.ToolCallData, link string) bool {
	return slices.ContainsFunc(approvals.AddressesOf(approvals.Request{Kind: d.Kind, Server: domain.Deref(d.Server), Input: d.Input, Preview: d.Subject()}),
		func(a string) bool { return fullLink(a) == link })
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

var (
	aLink    = regexp.MustCompile("https?://[^\\s\"<>\\\\`{}|^\\x{7f}-\\x{10ffff}]+")
	plainAnd = strings.NewReplacer("&amp;", "&", `\u0026`, "&")
)

func holdsLink(text, link string) bool {
	start, _, _ := strings.Cut(link, "&")
	if link == "" || !strings.Contains(text, start) {
		return false
	}
	text = plainAnd.Replace(text)
	for _, at := range aLink.FindAllStringIndex(text, -1) {
		if strings.HasPrefix(text[at[1]:], "…") {
			continue
		}
		for _, l := range strings.Split(text[at[0]:at[1]], "](") {
			for range 4 {
				if bareLink(l) == link || fullLink(l) == link {
					return true
				}
				if l == "" || !strings.ContainsRune(".,;:!?*_)]'", rune(l[len(l)-1])) {
					break
				}
				l = l[:len(l)-1]
			}
		}
	}
	return false
}

func usesBrowser(d domain.ToolCallData) bool {
	s := domain.Deref(d.Server)
	return s != "" && s != "acorn" && strings.HasPrefix(strings.ToLower(domain.Deref(d.Tool)), "browser")
}

func wasGiven(items []domain.Item, link string) bool {
	own := false
	for _, it := range items {
		switch linkIn(it, link) {
		case linkOwn:
			own = true
		case linkGiven:
			if !own || it.Kind == domain.KindUserMessage {
				return true
			}
		}
	}
	return false
}

func fullLink(raw string) string {
	bare := bareLink(raw)
	if _, part, ok := strings.Cut(raw, "#"); ok && part != "" && bare != "" {
		bare += "#" + part
	}
	return bare
}

func bareLink(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return strings.TrimSuffix(u.String(), "/")
}

func (f *Finder) seenLink(ctx context.Context, threadID string) func(string) bool {
	return func(raw string) bool {
		link := fullLink(raw)
		if link == "" {
			return false
		}
		items, err := f.store.ItemsByKind(ctx, threadID, linkKinds, 0, linkItems)
		return err == nil && wasGiven(items, link)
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
	return wasGiven(items, link)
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
