// Package chatexport writes the thread of a bot or a group as a Markdown
// file: who wrote what and when, one line for each step of a bot. It reads
// the thread page by page, so that a long one needs no memory.
package chatexport

import (
	"archive/zip"
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/secrets"
	"acorn/internal/store"
	"acorn/internal/usertz"
	"acorn/internal/vault"
)

// Limits of the attachments of one export.
const (
	MaxBytes = 2 << 30
	MaxFiles = 5000
)

// ErrNothing: no message is in the chosen time.
var ErrNothing = errors.New("nothing to export")

// ErrTooLarge: the attachments are more than one zip takes.
var ErrTooLarge = errors.New("too many attachments for one zip")

// Options say what goes into the file.
type Options struct {
	// From and To are the time range; To itself is not in it. Zero: no limit.
	From, To time.Time
	Thinking bool
	// Files: the attachments go along, in a zip.
	Files bool
}

// Export is a thread that is ready to be written.
type Export struct {
	// Name is a file name without extension.
	Name string

	st     *store.Store
	thread string
	title  string
	opt    Options
	loc    *time.Location
	now    time.Time
	scrub  *vault.Scrubber
	bots   map[string]string // id → name
	first  time.Time
	last   time.Time
	files  map[string]file // by upload id
	order  []string
}

type file struct {
	name string // in the zip, below "files/"
	path string
}

// New reads the thread once to see what is in it. title is the name of the
// bot or the group.
func New(ctx context.Context, st *store.Store, thread, title string, opt Options) (*Export, error) {
	return within(ctx, st, thread, title, opt, MaxBytes, MaxFiles)
}

func within(ctx context.Context, st *store.Store, thread, title string, opt Options, maxBytes int64, maxFiles int) (*Export, error) {
	x := &Export{st: st, thread: thread, title: title, opt: opt, loc: usertz.Location(ctx, st), now: domain.Now(),
		bots: map[string]string{}, files: map[string]file{}}
	var err error
	// The thread was cleaned when it was written; a secret that was added later
	// is taken out here.
	if x.scrub, err = secrets.Scrubber(ctx, st); err != nil {
		return nil, err
	}
	bots, err := st.Bots(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range bots {
		x.bots[b.ID] = b.Name
	}
	x.Name = fileName("Chat with " + x.scrub.String(title) + " " + x.now.In(x.loc).Format("2006-01-02"))
	var size int64
	used := map[string]bool{}
	err = x.each(ctx, func(it domain.Item) error {
		if x.block(it) == "" {
			return nil
		}
		if x.first.IsZero() || it.CreatedAt.Before(x.first) {
			x.first = it.CreatedAt
		}
		if it.CreatedAt.After(x.last) {
			x.last = it.CreatedAt
		}
		if !opt.Files {
			return nil
		}
		for _, a := range attachments(it) {
			if _, ok := x.files[a.ID]; ok {
				continue
			}
			up, err := st.Upload(ctx, a.ID)
			if errors.Is(err, store.ErrNotFound) {
				continue // its file is gone: the chat still names it
			}
			if err != nil {
				return err
			}
			fi, err := os.Lstat(up.Path)
			if errors.Is(err, fs.ErrNotExist) || err == nil && !fi.Mode().IsRegular() {
				continue
			}
			if err != nil {
				return err
			}
			if size += fi.Size(); size > maxBytes || len(x.files) == maxFiles {
				return ErrTooLarge
			}
			name := files.FreeName(cmp.Or(fileName(x.scrub.String(a.Name)), "file"), func(n string) bool { return used[strings.ToLower(n)] })
			used[strings.ToLower(name)] = true
			x.files[a.ID] = file{name, up.Path}
			x.order = append(x.order, a.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if x.first.IsZero() {
		return nil, ErrNothing
	}
	return x, nil
}

// each calls f with every item of the time range, the oldest first.
func (x *Export) each(ctx context.Context, f func(domain.Item) error) error {
	for after := int64(0); ; {
		items, err := x.st.ItemsAfter(ctx, x.thread, after, 300)
		if err != nil {
			return err
		}
		for _, it := range items {
			after = it.Seq
			if (!x.opt.From.IsZero() && it.CreatedAt.Before(x.opt.From)) || (!x.opt.To.IsZero() && !it.CreatedAt.Before(x.opt.To)) {
				continue
			}
			if err := f(it); err != nil {
				return err
			}
		}
		if len(items) < 300 {
			return nil
		}
	}
}

// Markdown writes the chat.
func (x *Export) Markdown(ctx context.Context, out io.Writer) error {
	w := bufio.NewWriterSize(out, 32<<10)
	const day = "Monday, 2 January 2006"
	first, last := x.first.In(x.loc).Format(day), x.last.In(x.loc).Format(day)
	if first != last {
		first += " to " + last
	}
	fmt.Fprintf(w, "# Chat with %s\n\n%s\n\nExported on %s (%s)\n", inline(x.scrub.String(x.title)), first,
		x.now.In(x.loc).Format("2 January 2006, 15:04"), usertz.Label(x.loc))
	today := ""
	err := x.each(ctx, func(it domain.Item) error {
		b := x.block(it)
		if b == "" {
			return nil
		}
		if d := it.CreatedAt.In(x.loc).Format(day); d != today {
			today = d
			fmt.Fprintf(w, "\n## %s\n", d)
		}
		_, err := w.WriteString("\n" + strings.TrimRight(b, "\n") + "\n")
		return err
	})
	if err != nil {
		return err
	}
	return w.Flush()
}

// Zip writes the chat and its attachments. With pdf, that is the chat;
// without, it goes in as Markdown.
func (x *Export) Zip(ctx context.Context, out io.Writer, pdf io.Reader) error {
	zw := zip.NewWriter(out)
	ext := ".md"
	if pdf != nil {
		ext = ".pdf"
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: x.Name + ext, Modified: x.now, Method: zip.Deflate})
	if err != nil {
		return err
	}
	if pdf != nil {
		_, err = io.Copy(w, pdf)
	} else {
		err = x.Markdown(ctx, w)
	}
	if err != nil {
		return err
	}
	for _, id := range x.order {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := addFile(zw, x.files[id]); err != nil {
			return err
		}
	}
	return zw.Close()
}

func addFile(zw *zip.Writer, f file) error {
	src, err := os.Open(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // removed since: the rest still counts
	}
	if err != nil {
		return err
	}
	defer src.Close()
	h := &zip.FileHeader{Name: "files/" + f.name, Method: zip.Deflate}
	if fi, err := src.Stat(); err == nil {
		h.Modified = fi.ModTime()
	}
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, src)
	return err
}

func attachments(it domain.Item) (out []domain.AttachmentRef) {
	switch it.Kind {
	case domain.KindUserMessage:
		return data[domain.UserMessageData](it).Attachments
	case domain.KindFiles:
		for _, f := range data[domain.FilesData](it).Files {
			out = append(out, f.AttachmentRef)
		}
	}
	return out
}

func data[T any](it domain.Item) (v T) {
	_ = json.Unmarshal(it.Data, &v)
	return v
}

// clean takes the values of secrets out of an item, before a mark of
// Markdown gets into one of them and hides it.
func (x *Export) clean(it domain.Item) domain.Item {
	if x.scrub.Empty() {
		return it
	}
	if it.Text != nil {
		s := x.scrub.String(*it.Text)
		it.Text = &s
	}
	raw, err := x.scrub.JSON(it.Data)
	if err != nil {
		raw = nil // not JSON: then nothing of it can be shown
	}
	it.Data = raw
	return it
}

// block is one item as Markdown; "" for what the file leaves out.
func (x *Export) block(it domain.Item) string {
	if it.Status == domain.ItemQueued || it.Status == domain.ItemStreaming {
		return "" // not said yet
	}
	it = x.clean(it)
	text := ""
	if it.Text != nil {
		text = strings.TrimSpace(*it.Text)
	}
	at := it.CreatedAt.In(x.loc).Format("15:04")
	line := func(s string) string { return "*" + at + " · " + inline(s) + "*" }
	said := func(who, more string, parts ...string) string {
		head := "**" + inline(who) + "** · " + at
		if more != "" {
			head += " · " + inline(more)
		}
		return strings.Join(append([]string{head}, nonEmpty(parts)...), "\n\n")
	}
	cancelled := it.Status == domain.ItemCancelled
	switch it.Kind {
	case domain.KindUserMessage:
		if cancelled {
			return ""
		}
		d := data[domain.UserMessageData](it)
		parts := []string{}
		if r := d.ReplyTo; r != nil {
			parts = append(parts, quote("In reply to "+x.name(r.Author)+": "+cmp.Or(r.Quote, r.Excerpt)))
		}
		for _, q := range d.Quotes {
			parts = append(parts, quote(cmp.Or(q.Quote, q.Excerpt)), closeFences(q.Comment))
		}
		parts = append(parts, closeFences(text), x.fileLines(d.Attachments))
		more := ""
		if s := d.Source; s != nil {
			more = "via " + string(s.Kind)
			switch s.Kind {
			case domain.SourceTelegram:
				more = "via Telegram"
			case domain.SourceSlack:
				more = "via Slack"
			}
			if s.From != "" {
				more += ", " + s.From
			}
		} else if d.Call != "" {
			more = "in a call"
		}
		return said(x.name(it.Author), more, parts...)
	case domain.KindAssistantMessage:
		if text == "" {
			return ""
		}
		return said(x.name(it.Author), "", closeFences(text))
	case domain.KindThinking:
		if !x.opt.Thinking || text == "" {
			return ""
		}
		return said(x.name(it.Author), "thinking", quote(closeFences(text)))
	case domain.KindToolCall:
		d := data[domain.ToolCallData](it)
		if d.Title == "" {
			return ""
		}
		s := x.name(it.Author) + ": " + d.Title
		switch {
		case d.Stopped || cancelled:
			s += " (stopped)"
		case d.Status == "failed":
			s += " (failed)"
		}
		return line(s)
	case domain.KindApproval:
		d := data[domain.ApprovalRequest](it)
		if d.Title == "" {
			return ""
		}
		return line("Question to you: " + d.Title + " (" + strings.ReplaceAll(string(d.State), "_", " ") + ")")
	case domain.KindBotMessage:
		d := data[domain.BotMessageData](it)
		return said(x.bot(d.FromBotID)+" to "+x.bot(d.ToBotID), "", closeFences(text))
	case domain.KindFiles:
		return said(x.name(it.Author), "", closeFences(text), x.fileLines(attachments(it)))
	case domain.KindRoutineRun:
		return line("Routine “" + data[domain.RoutineRunData](it).RoutineName + "”")
	case domain.KindPage:
		d := data[domain.PageCardData](it)
		return line("Page “" + d.Title + "” " + d.Action)
	case domain.KindError:
		return line("Error: " + text)
	case domain.KindSystem:
		if cancelled || text == "" {
			return ""
		}
		return line(text)
	case domain.KindMeeting, domain.KindHandoff, domain.KindRoutineNotice, domain.KindTaskResults:
		if cancelled || text == "" {
			return ""
		}
		return line(text)
	}
	return "" // bookkeeping: plans, summaries, sign-in cards
}

func (x *Export) name(a domain.Author) string {
	if a.Type == domain.AuthorUser {
		return "You"
	}
	if a.ID != nil {
		if n := x.bots[*a.ID]; n != "" {
			return n
		}
	}
	if a.Name != nil && *a.Name != "" {
		return *a.Name
	}
	return x.title
}

func (x *Export) bot(id string) string {
	if n := x.bots[id]; n != "" {
		return n
	}
	return "A deleted bot"
}

// fileLines names the attachments, with a link when they go along.
func (x *Export) fileLines(list []domain.AttachmentRef) string {
	var out []string
	for _, a := range list {
		if f, ok := x.files[a.ID]; ok {
			out = append(out, "- ["+inline(f.name)+"](files/"+url.PathEscape(f.name)+")")
		} else {
			out = append(out, "- "+inline("Attachment: "+a.Name))
		}
	}
	return strings.Join(out, "\n")
}

// inline is text on one line, without the marks of Markdown.
func inline(s string) string {
	s = domain.Truncate(strings.Join(strings.Fields(s), " "), 300)
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`, "<", `\<`).Replace(s)
}

func quote(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return "> " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n> ")
}

// closeFences ends a code block that a message left open: it would swallow
// the rest of the file.
func closeFences(s string) string {
	open := ""
	for l := range strings.Lines(s) {
		l = strings.TrimRight(l, "\r\n ")
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) > 3 {
			continue
		}
		mark := ""
		for _, c := range []string{"`", "~"} {
			if n := len(t) - len(strings.TrimLeft(t, c)); n >= 3 {
				mark = t[:n]
			}
		}
		switch {
		case mark == "":
		case open == "":
			if mark[0] == '~' || !strings.Contains(t[len(mark):], "`") {
				open = mark
			}
		case mark[0] == open[0] && len(mark) >= len(open) && t == mark:
			open = ""
		}
	}
	if open != "" {
		s += "\n" + open
	}
	return s
}

func nonEmpty(in []string) (out []string) {
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func fileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Trim(domain.Truncate(strings.Join(strings.Fields(s), " "), 120), " .…")
}
