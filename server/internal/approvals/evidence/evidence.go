// Package evidence collects what the safety check judges by: what the user said
// in a thread, whether an address was given to a bot or made up by it, and what
// stands in the files that a command would run or read. It reads the store and
// the folders of the bots, and changes nothing.
package evidence

import (
	"context"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/outside"
	"acorn/internal/store"
)

const (
	saidMessages = 6
	saidRunes    = 1500
)

// Finder collects the evidence.
type Finder struct {
	store     *store.Store
	files     *files.Manager
	approvals *approvals.Service
	now       func() time.Time
}

func New(st *store.Store, f *files.Manager, a *approvals.Service, now func() time.Time) *Finder {
	return &Finder{store: st, files: f, approvals: a, now: now}
}

// Thread fills in what the check asks about the thread of the work.
func (f *Finder) Thread(ctx context.Context, info *approvals.TurnInfo, thread string) {
	info.Pressed = f.userPressed(ctx, thread)
	info.Seen = f.seenLink(ctx, thread)
	info.Label = f.clickLabel(ctx, thread)
	info.Move = f.mayMove(ctx, thread)
	info.Before = f.wroteBefore(ctx, thread)
}

// UserSaid lists the last messages the user wrote in a thread. Emails are
// not among them: anybody can write any sender on one. A message that Acorn
// wrote when the user pressed a button is in userPressed.
func (f *Finder) UserSaid(ctx context.Context, threadID string) []string {
	return f.userMessages(ctx, threadID, false)
}

func (f *Finder) userPressed(ctx context.Context, threadID string) []string {
	return f.userMessages(ctx, threadID, true)
}

func (f *Finder) userMessages(ctx context.Context, threadID string, prepared bool) []string {
	if threadID == "" {
		return nil
	}
	items, err := f.store.ItemsByKind(ctx, threadID, []domain.ItemKind{domain.KindUserMessage}, 0, saidMessages)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		var d domain.UserMessageData
		_ = json.Unmarshal(it.Data, &d)
		if d.Source != nil && d.Source.Kind == domain.SourceEmail || d.Prepared != prepared {
			continue
		}
		text := strings.TrimSpace(domain.Deref(it.Text))
		for _, a := range d.Attachments {
			text += "\n[attached: " + a.Name + "]"
		}
		if text != "" {
			out = append(out, domain.Truncate(text, saidRunes))
		}
	}
	return out
}

// wroteBefore is what the bot wrote just before the last message of the user.
func (f *Finder) wroteBefore(ctx context.Context, threadID string) func() string {
	return func() string {
		last, err := f.store.ItemsByKind(ctx, threadID, []domain.ItemKind{domain.KindUserMessage}, 0, 1)
		if err != nil || len(last) == 0 {
			return ""
		}
		l, err := f.store.ItemsByKind(ctx, threadID, []domain.ItemKind{domain.KindUserMessage, domain.KindAssistantMessage}, last[0].Seq, 1)
		if err != nil || len(l) == 0 || l[0].Kind != domain.KindAssistantMessage {
			return ""
		}
		return domain.Deref(l[0].Text)
	}
}

var (
	urlInText = regexp.MustCompile(`https?://[^\s'"<>|)\\]+`)
	// fetches are programs that bring text from elsewhere.
	fetches = regexp.MustCompile(`(^|[\s;&|(/])(curl|wget|http|https|gh|git\s+(clone|pull|fetch)|ssh|scp|rsync|sftp|aws|gcloud|lynx|w3m|yt-dlp|npx|uvx|pip|npm|pnpm|himalaya|mutt)(\s|$)`)
)

// SourcesOf lists the sources a tool call of the brain reads from.
func SourcesOf(d domain.ToolCallData) []outside.Source {
	subject := d.Subject()
	host := func(raw string) string {
		if u, err := url.Parse(raw); err == nil {
			return strings.ToLower(u.Hostname())
		}
		return ""
	}
	var out []outside.Source
	switch d.Kind {
	case "fetch":
		label := host(subject)
		if label == "" {
			label = "A web search"
		}
		out = append(out, outside.Source{Kind: "web", Label: label})
	case "execute":
		urls := urlInText.FindAllString(subject, 5)
		for _, u := range urls {
			if h := host(u); h != "" && h != "localhost" && h != "127.0.0.1" {
				out = append(out, outside.Source{Kind: "web", Label: h})
			}
		}
		if len(out) == 0 && fetches.MatchString(subject) {
			out = append(out, outside.Source{Kind: "web", Label: "A command that reads from the network"})
		}
	case "read":
		for _, dir := range []string{"/uploads/", "/Downloads/", "/downloads/"} {
			if strings.Contains(subject, dir) {
				out = append(out, outside.Source{Kind: "file", Label: "File “" + path.Base(subject) + "”"})
				break
			}
		}
	}
	if len(out) == 0 && strings.Contains(strings.ToLower(d.Title), "web search") {
		out = append(out, outside.Source{Kind: "web", Label: "A web search"})
	}
	return out
}
