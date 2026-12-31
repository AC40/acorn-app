package chatexport

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

const secret = "tok_en*with_marks"

type chat struct {
	t   *testing.T
	st  *store.Store
	bot domain.Bot
	at  time.Time
}

func newChat(t *testing.T) *chat {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := usertz.Set(ctx, st, "UTC"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 23, 15, 4, 0, 0, time.UTC)
	b := domain.Bot{ID: domain.NewID(), Handle: "ada", Name: "Ada", ThreadID: domain.NewID(), CreatedAt: at, UpdatedAt: at}
	if err := st.CreateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSecret(ctx, domain.Secret{ID: "s1", Name: "TOKEN", CreatedAt: at}, secret); err != nil {
		t.Fatal(err)
	}
	return &chat{t, st, b, at}
}

func (c *chat) add(kind domain.ItemKind, text string, data any, after time.Duration) {
	c.t.Helper()
	author := domain.Author{Type: domain.AuthorBot, ID: &c.bot.ID}
	if kind == domain.KindUserMessage {
		author = domain.Author{Type: domain.AuthorUser}
	}
	if data == nil {
		data = map[string]any{}
	}
	it := domain.Item{ThreadID: c.bot.ThreadID, Kind: kind, Author: author, Status: domain.ItemDone, Text: &text,
		Data: domain.MustJSON(data), CreatedAt: c.at.Add(after)}
	if err := c.st.CreateItem(context.Background(), &it); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chat) upload(name, text string) domain.AttachmentRef {
	c.t.Helper()
	p := filepath.Join(c.t.TempDir(), "x")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		c.t.Fatal(err)
	}
	a := domain.AttachmentRef{ID: domain.NewID(), Name: name, MimeType: "text/plain", Size: int64(len(text))}
	if err := c.st.CreateUpload(context.Background(), domain.Upload{AttachmentRef: a, Path: p, CreatedAt: c.at}); err != nil {
		c.t.Fatal(err)
	}
	return a
}

func (c *chat) export(opt Options) *Export {
	c.t.Helper()
	x, err := New(context.Background(), c.st, c.bot.ThreadID, c.bot.Name, opt)
	if err != nil {
		c.t.Fatal(err)
	}
	return x
}

func (c *chat) markdown(opt Options) string {
	c.t.Helper()
	var b bytes.Buffer
	if err := c.export(opt).Markdown(context.Background(), &b); err != nil {
		c.t.Fatal(err)
	}
	return b.String()
}

func TestMarkdown(t *testing.T) {
	c := newChat(t)
	c.add(domain.KindUserMessage, "Write the plan", nil, 0)
	c.add(domain.KindThinking, "Hmm, a plan", nil, time.Minute)
	c.add(domain.KindToolCall, "", domain.ToolCallData{Title: "Run `ls *`", Status: "failed"}, 2*time.Minute)
	c.add(domain.KindAssistantMessage, "Here:\n\n```sh\necho hi", nil, 3*time.Minute)
	c.add(domain.KindTurnSummary, "", nil, 3*time.Minute)
	c.add(domain.KindUserMessage, "Thanks", nil, 24*time.Hour)
	got := c.markdown(Options{})
	want := "\n**You** · 15:04\n\nWrite the plan\n\n*15:06 · Ada: Run \\`ls \\*\\` (failed)*\n\n**Ada** · 15:07\n\nHere:\n\n```sh\necho hi\n```\n\n" +
		"## Thursday, 24 December 2026\n\n**You** · 15:04\n\nThanks\n"
	if !strings.HasPrefix(got, "# Chat with Ada\n\nWednesday, 23 December 2026 to Thursday, 24 December 2026\n") ||
		!strings.Contains(got, "\n## Wednesday, 23 December 2026\n") || !strings.HasSuffix(got, want) {
		t.Fatalf("got:\n%s", got)
	}
	if strings.Contains(got, "Hmm") {
		t.Error("thinking is in it")
	}
	if got := c.markdown(Options{Thinking: true}); !strings.Contains(got, "**Ada** · 15:05 · thinking\n\n> Hmm, a plan") {
		t.Errorf("thinking:\n%s", got)
	}
}

func TestMarkdownShowsTheTimeOfTheUser(t *testing.T) {
	for zone, want := range map[string]string{
		"Europe/Berlin":    "\n## Wednesday, 23 December 2026\n\n**You** · 16:04\n",
		"America/New_York": "\n## Wednesday, 23 December 2026\n\n**You** · 10:04\n",
		"Asia/Tokyo":       "\n## Thursday, 24 December 2026\n\n**You** · 00:04\n",
	} {
		c := newChat(t)
		if err := usertz.Set(t.Context(), c.st, zone); err != nil {
			t.Fatal(err)
		}
		c.add(domain.KindUserMessage, "Write the plan", nil, 0)
		if got := c.markdown(Options{}); !strings.Contains(got, want) {
			t.Errorf("%s:\n%s", zone, got)
		}
	}
}

func TestTimeRange(t *testing.T) {
	c := newChat(t)
	for i := range 700 {
		c.add(domain.KindUserMessage, "m"+string(rune('a'+i%26)), nil, time.Duration(i)*time.Minute)
	}
	if n := strings.Count(c.markdown(Options{}), "**You**"); n != 700 {
		t.Fatalf("whole: %d", n)
	}
	r := Options{From: c.at.Add(10 * time.Minute), To: c.at.Add(320 * time.Minute)}
	if n := strings.Count(c.markdown(r), "**You**"); n != 310 {
		t.Fatalf("range: %d", n)
	}
	if _, err := New(context.Background(), c.st, c.bot.ThreadID, "Ada", Options{From: c.at.AddDate(1, 0, 0)}); !errors.Is(err, ErrNothing) {
		t.Fatalf("empty: %v", err)
	}
}

func TestSecretsStayOut(t *testing.T) {
	c := newChat(t)
	c.add(domain.KindUserMessage, "use "+secret, domain.UserMessageData{Attachments: []domain.AttachmentRef{{ID: "gone", Name: secret + ".txt"}}}, 0)
	c.add(domain.KindToolCall, "", domain.ToolCallData{Title: "curl " + secret, Status: "completed"}, 0)
	c.add(domain.KindError, "failed with "+secret, nil, 0)
	got := c.markdown(Options{Thinking: true})
	for _, bad := range []string{secret, inline(secret), "with_marks", `with\_marks`} {
		if strings.Contains(got, bad) {
			t.Fatalf("%q is in:\n%s", bad, got)
		}
	}
}

func TestNoExportWhenASecretCannotBeRead(t *testing.T) {
	c := newChat(t)
	c.add(domain.KindUserMessage, "use "+secret, nil, 0)
	if _, err := c.st.DB().Exec(`UPDATE secrets SET sealed = x'00'`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(t.Context(), c.st, c.bot.ThreadID, "Ada", Options{}); err == nil {
		t.Fatal("the chat was given out as if it were clean")
	}
}

func TestTheAttachmentsHaveALimit(t *testing.T) {
	c := newChat(t)
	c.add(domain.KindUserMessage, "", domain.UserMessageData{Attachments: []domain.AttachmentRef{c.upload("a.txt", "one"), c.upload("b.txt", "two")}}, 0)
	for _, x := range []struct {
		bytes int64
		files int
		want  error
	}{{6, 2, nil}, {5, 2, ErrTooLarge}, {6, 1, ErrTooLarge}} {
		if _, err := within(t.Context(), c.st, c.bot.ThreadID, "Ada", Options{Files: true}, x.bytes, x.files); !errors.Is(err, x.want) {
			t.Errorf("%d bytes, %d files: %v", x.bytes, x.files, err)
		}
	}
	if _, err := c.st.DB().Exec(`ALTER TABLE uploads RENAME TO away`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(t.Context(), c.st, c.bot.ThreadID, "Ada", Options{Files: true}); err == nil {
		t.Error("an export without its attachments")
	}
}

func TestZip(t *testing.T) {
	c := newChat(t)
	a, b := c.upload("plan.txt", "one"), c.upload("../Plan.txt", "two")
	c.add(domain.KindUserMessage, "", domain.UserMessageData{Attachments: []domain.AttachmentRef{a, {ID: "gone", Name: "old.txt"}}}, 0)
	c.add(domain.KindFiles, "Done", domain.FilesData{Files: []domain.SentFile{{AttachmentRef: b}, {AttachmentRef: a}}}, time.Minute)
	read := func(pdf io.Reader) map[string]string {
		var buf bytes.Buffer
		if err := c.export(Options{Files: true}).Zip(context.Background(), &buf, pdf); err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range zr.File {
			rc, _ := f.Open()
			raw, _ := io.ReadAll(rc)
			rc.Close()
			out[plain(f.Name)] = string(raw)
		}
		return out
	}
	got := read(nil)
	if len(got) != 3 || got["files/plan.txt"] != "one" || got["files/Plan 2.txt"] != "two" {
		t.Fatalf("%v", got)
	}
	md := got["chat.md"]
	if !strings.Contains(md, "- [plan.txt](files/plan.txt)") || !strings.Contains(md, "- Attachment: old.txt") {
		t.Fatalf("links:\n%s", md)
	}
	if got := read(strings.NewReader("%PDF")); got["chat.pdf"] != "%PDF" || got["files/plan.txt"] != "one" || got["chat.md"] != "" {
		t.Fatalf("pdf: %v", got)
	}
}

func plain(name string) string {
	if strings.HasPrefix(name, "Chat with Ada ") {
		return "chat" + filepath.Ext(name)
	}
	return name
}

func TestCloseFences(t *testing.T) {
	for in, want := range map[string]string{
		"a":                       "a",
		"```\nx":                  "```\nx\n```",
		"```\nx\n```":             "```\nx\n```",
		"````\n```\nx":            "````\n```\nx\n````",
		"~~~\n```":                "~~~\n```\n~~~",
		"```go x```":              "```go x```",
		"text\n```go\nx\n```  \n": "text\n```go\nx\n```  \n",
	} {
		if got := closeFences(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
