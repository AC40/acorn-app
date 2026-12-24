package acorntools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/pages"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
)

// Limits of attach_file.
const (
	MaxAttachFiles = 10
	MaxAttachSize  = 100 << 20
)

func (p *Provider) turnOf(call tools.Call) string {
	if call.TurnID != "" {
		return call.TurnID
	}
	if p.Messenger != nil {
		return p.Messenger.CurrentTurn(p.sessionKey(context.Background(), call))
	}
	return ""
}

// callThread is the group's thread for a call from a group session, else
// "" (the bot's own thread).
func (p *Provider) callThread(ctx context.Context, call tools.Call) string {
	if g, ok := p.callGroup(ctx, call); ok {
		return g.ThreadID
	}
	return ""
}

// fileTools send files into the thread.
func (p *Provider) fileTools(pages bool) []tools.Tool {
	hint := ""
	if pages {
		hint = " For a document you keep up to date, use a page (page_write) instead."
	}
	type attachArgs struct {
		Path    string   `json:"path"`
		Paths   []string `json:"paths"`
		Caption string   `json:"caption"`
	}
	return []tools.Tool{{
		Name: "attach_file", Kind: "acorn", Annotations: writes(),
		Description: fmt.Sprintf("Send files from your home folder or the shared folder into the chat, so the user sees them in the conversation: pictures show inline, PDFs and text files get a preview, other files a download. Give path (or paths, at most %d, each at most 100 MB) and an optional one-line caption. The chat keeps a copy of each file as it is now: later changes to the file do not change what was sent. Read a file you did not make before you send it.", MaxAttachFiles) + hint,
		InputSchema: obj(map[string]any{
			"path":    str("A file path: absolute, ~/…, or relative to your home folder."),
			"paths":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Several file paths at once."},
			"caption": str("A short line shown with the files (optional)."),
		}),
		Handler: handler(func(ctx context.Context, call tools.Call, a attachArgs) (tools.Result, error) {
			paths := a.Paths
			if a.Path != "" {
				paths = append([]string{a.Path}, paths...)
			}
			if len(paths) == 0 {
				return tools.Result{}, errors.New("give path (or paths)")
			}
			if len(paths) > MaxAttachFiles {
				return tools.Result{}, fmt.Errorf("at most %d files at a time", MaxAttachFiles)
			}
			// In a group the files go to the group's thread.
			bot, _, err := p.callBot(ctx, call)
			if err != nil {
				return tools.Result{}, err
			}
			sent, err := p.SendFiles(ctx, bot, paths, strings.TrimSpace(a.Caption), p.turnOf(call))
			if err != nil {
				return tools.Result{}, err
			}
			names := make([]string, len(sent))
			for i, f := range sent {
				names[i] = fmt.Sprintf("%s (%s)", f.Name, humanSize(f.Size))
			}
			return tools.Text("Sent to the chat: " + strings.Join(names, ", ") + "."), nil
		}),
	}}
}

// SendFiles copies files of a bot into uploads and puts them into its
// thread as one files item. Nothing is sent when one path is refused.
func (p *Provider) SendFiles(ctx context.Context, bot domain.Bot, paths []string, caption, turnID string) ([]domain.SentFile, error) {
	type src struct {
		root, rel string
		r         files.Root
	}
	var srcs []src
	for _, ph := range paths {
		rootName, rel, root, err := p.Files.BotPath(bot.Handle, bot.ID, ph)
		if errors.Is(err, files.ErrOutside) {
			return nil, fmt.Errorf("%s is outside your home folder and the shared folder; copy it there first", ph)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %v", ph, err)
		}
		f, fi, err := root.Open(rel)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%s does not exist", ph)
			}
			return nil, fmt.Errorf("%s: %v", ph, err)
		}
		f.Close()
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", ph)
		}
		if fi.Size() > MaxAttachSize {
			return nil, fmt.Errorf("%s is %s; at most 100 MB can be sent", ph, humanSize(fi.Size()))
		}
		srcs = append(srcs, src{rootName, rel, root})
	}
	var out []domain.SentFile
	for _, s := range srcs {
		f, _, err := s.r.Open(s.rel)
		if err != nil {
			return nil, err
		}
		up, err := p.Files.SaveUpload(f.Name(), f, MaxAttachSize)
		f.Close()
		if err != nil {
			return nil, err
		}
		if err := p.Store.CreateUpload(ctx, up); err != nil {
			return nil, err
		}
		out = append(out, domain.SentFile{AttachmentRef: up.AttachmentRef, Source: domain.FileSource{Root: s.root, Path: s.rel}})
	}
	it := &domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindFiles, Author: threads.BotAuthor(bot), Status: domain.ItemDone,
		Data: domain.MustJSON(domain.FilesData{Files: out})}
	if turnID != "" {
		it.TurnID = domain.StrPtr(turnID)
	}
	if caption != "" {
		it.Text = domain.StrPtr(domain.Truncate(caption, 2000))
	}
	if p.Threads == nil {
		return nil, errors.New("the chat cannot take files on this server")
	}
	if err := p.Threads.Create(ctx, it); err != nil {
		return nil, err
	}
	return out, nil
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+512)>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

type pageWriteArgs struct {
	Name, Title, Format, Content string
}

type pageUpdateArgs struct {
	Name    string       `json:"name"`
	Title   string       `json:"title"`
	Edits   []pages.Edit `json:"edits"`
	Section string       `json:"section"`
	Content *string      `json:"content"`
}

// pageTools let a bot keep pages. Writing asks only with the careful preset
// or a rule: every earlier version of a page can be restored.
func (p *Provider) pageTools() []tools.Tool {
	type nameArgs struct {
		Name    string `json:"name"`
		Version int    `json:"version"`
	}
	t := []tools.Tool{
		{
			Name: "page_write", Kind: "acorn", Annotations: writes(),
			Description: "Create a page, or replace one of yours with the same name. A page is a document you keep up to date for the user: a report, tracker, dashboard or plan. The user opens it from a card in the chat and from Library › Pages, and an open page reloads when you change it. format \"markdown\" (tables and code blocks work) or \"html\" (a full page; it runs in a sandbox with scripts but without network: put all data, CSS and JS inline, and images as data: URLs). A link acorn://action?text=<url-encoded text> in a page is a button: after the user confirms, that text comes to you as their message. For data that lives on (a tracker, a list of deals or tasks) put a table on the page with data_create and show it with an acorn block, instead of a Markdown table. Use the same name to change a page instead of making a new one. Every change keeps the earlier version (the last 20), and the user can restore one.",
			InputSchema: obj(map[string]any{
				"name":    str("Short id of the page, lowercase with hyphens, like \"open-deals\"."),
				"title":   str("Title shown to the user."),
				"format":  enum("markdown or html (default markdown).", "markdown", "html"),
				"content": str("The whole page."),
			}, "name", "title", "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a pageWriteArgs) (tools.Result, error) {
				pg, created, err := p.Pages.Write(ctx, pages.WriteInput{BotID: call.BotID, Name: a.Name, Title: a.Title,
					Format: a.Format, Content: a.Content, TurnID: p.turnOf(call), ThreadID: p.callThread(ctx, call)})
				if err != nil {
					return tools.Result{}, err
				}
				verb := "Updated"
				if created {
					verb = "Created"
				}
				return tools.Text(fmt.Sprintf("%s page %q (%s, version %d). The user sees a card for it in the chat.", verb, pg.Name, pg.Title, pg.Version) + p.blockNotes(ctx, call.BotID, pg.Name)), nil
			}),
		},
		{
			Name: "page_update", Kind: "acorn", Annotations: writes(),
			Description: "Change part of one of your pages without sending all of it. edits: [{find, replace}] replaces text (each find must occur exactly once). section + content: replaces what is under a Markdown heading (the heading text, up to the next heading of the same level) or the inside of an HTML element by its id. title renames it. All changes apply together or not at all.",
			InputSchema: obj(map[string]any{
				"name": str("The page name."),
				"edits": map[string]any{"type": "array", "description": "Text replacements.", "items": obj(map[string]any{
					"find":    str("Exact text that occurs once on the page."),
					"replace": str("The new text."),
				}, "find", "replace")},
				"section": str("Heading text (Markdown) or element id (HTML) of the part to replace."),
				"content": str("New content of that section."),
				"title":   str("New title (optional)."),
			}, "name"),
			Handler: handler(func(ctx context.Context, call tools.Call, a pageUpdateArgs) (tools.Result, error) {
				pg, err := p.Pages.Update(ctx, pages.UpdateInput{BotID: call.BotID, Name: a.Name, Title: a.Title, Edits: a.Edits,
					Section: a.Section, SectionContent: a.Content, TurnID: p.turnOf(call), ThreadID: p.callThread(ctx, call)})
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text(fmt.Sprintf("Updated page %q (version %d).", pg.Name, pg.Version) + p.blockNotes(ctx, call.BotID, pg.Name)), nil
			}),
		},
		{
			Name: "page_read", Kind: "acorn", Annotations: readOnly(),
			Description: "Read one of your pages as it is now (or an earlier kept version).",
			InputSchema: obj(map[string]any{
				"name":    str("The page name."),
				"version": num("An earlier version number (optional)."),
			}, "name"),
			Handler: handler(func(ctx context.Context, call tools.Call, a nameArgs) (tools.Result, error) {
				pg, err := p.ownPage(ctx, call.BotID, a.Name)
				if err != nil {
					return tools.Result{}, err
				}
				title, format, content, version := pg.Title, pg.Format, domain.Deref(pg.Content), pg.Version
				if a.Version > 0 && a.Version != pg.Version {
					v, err := p.Store.PageVersion(ctx, pg.ID, a.Version)
					if err != nil {
						return tools.Result{}, fmt.Errorf("version %d of %q is not kept (only the last %d are)", a.Version, pg.Name, store.PageVersionsKept)
					}
					title, format, content, version = v.Title, v.Format, domain.Deref(v.Content), v.Version
				}
				head := fmt.Sprintf("Page %q · %s · %s · version %d of %d · updated %s\n\n", pg.Name, title, format, version, pg.Version,
					pg.UpdatedAt.Format("2006-01-02 15:04 UTC"))
				p.markPage(ctx, call, pg)
				return tools.Text(head + content), nil
			}),
		},
		{
			Name: "page_list", Kind: "acorn", Annotations: readOnly(),
			Description: "List your pages, the newest change first.",
			InputSchema: obj(map[string]any{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				ps, err := p.Store.Pages(ctx, store.PageFilter{BotID: call.BotID})
				if err != nil {
					return tools.Result{}, err
				}
				if len(ps) == 0 {
					return tools.Text("You have no pages yet. page_write makes one."), nil
				}
				var b strings.Builder
				for _, pg := range ps {
					fmt.Fprintf(&b, "- %s · %q · %s · version %d · updated %s\n", pg.Name, pg.Title, pg.Format, pg.Version,
						pg.UpdatedAt.Format("2006-01-02 15:04 UTC"))
				}
				return tools.Text(b.String()), nil
			}),
		},
	}
	del := tools.Tool{
		Name: "page_delete", Kind: "acorn", Annotations: destructive(),
		Description: "Delete one of your pages with its history and its data, for good. Cards in the chat then show it as deleted.",
		InputSchema: obj(map[string]any{"name": str("The page name.")}, "name"),
		Handler: handler(func(ctx context.Context, call tools.Call, a nameArgs) (tools.Result, error) {
			pg, err := p.ownPage(ctx, call.BotID, a.Name)
			if err != nil {
				return tools.Result{}, err
			}
			if err := p.Pages.Delete(ctx, pg); err != nil {
				return tools.Result{}, err
			}
			return tools.Text(fmt.Sprintf("Deleted page %q.", pg.Name)), nil
		}),
	}
	del.Annotations.Title = "Delete page"
	for i, changes := range map[int]changesFunc{0: p.pageWriteChanges, 1: p.pageUpdateChanges} {
		t[i] = p.gated(t[i], argString("name"), changes)
	}
	return append(t, p.gated(del, argString("name")))
}

func (p *Provider) ownPage(ctx context.Context, botID, name string) (domain.Page, error) {
	pg, err := p.Store.PageByName(ctx, botID, strings.TrimSpace(name))
	if errors.Is(err, store.ErrNotFound) {
		return pg, fmt.Errorf("you have no page named %q (page_list shows your pages)", name)
	}
	return pg, err
}
