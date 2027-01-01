package acorntools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/pages"
	"acorn/internal/store"
	"acorn/internal/tools"
)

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

func (p *Provider) pageTools() []tools.Tool {
	type nameArgs struct {
		Name    string `json:"name"`
		Version int    `json:"version"`
	}
	return tools.Merge([]tools.Tool{
		p.gated(tools.Tool{
			Name: "page_write", Class: works, Answer: tools.Clean,
			Description: "Create a page, or replace one of yours with the same name. A page is a document you keep up to date for the user: a report, table, dashboard or plan. The user opens it from a card in the chat and from Library › Pages, and an open page reloads when you change it. format \"markdown\" (tables and code blocks work) or \"html\" (a full page; it runs in a sandbox with scripts but without network: put all data, CSS and JS inline, and images as data: URLs). A link acorn://action?text=<url-encoded text> in a page is a button: after the user confirms, that text comes to you as their message. A Markdown page can also have buttons that do something at once: a fenced code block of the language acorn with button: <label> and one of routine: <routine name>, message: <text to you> or task: <work for you in the background>, and style: primary for the main one. An html page lists its buttons in <script type=\"application/json\" id=\"acorn-actions\">{\"key\": {\"label\": \"…\", \"routine\": \"…\"}}</script> and runs one with await acorn.action(\"key\"), which gives {state: done | failed | cancelled}. Use the same name to change a page instead of making a new one. Every change keeps the earlier version (the last 20), and the user can restore one.",
			InputSchema: tools.Schema(tools.Props{
				"name":    tools.Str("Short id of the page, lowercase with hyphens, like \"open-deals\"."),
				"title":   tools.Str("Title shown to the user."),
				"format":  tools.Enum("markdown or html (default markdown).", "markdown", "html"),
				"content": tools.Str("The whole page."),
			}, "name", "title", "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a pageWriteArgs) (tools.Result, error) {
				at := p.Engine.PlaceOfCall(ctx, call)
				pg, created, err := p.Pages.Write(ctx, pages.WriteInput{BotID: call.BotID, Name: a.Name, Title: a.Title,
					Format: a.Format, Content: a.Content, TurnID: at.Turn, ThreadID: at.Group.ThreadID})
				if err != nil {
					return tools.Result{}, err
				}
				verb := "Updated"
				if created {
					verb = "Created"
				}
				return tools.Text(fmt.Sprintf("%s page %q (%s, version %d). The user sees a card for it in the chat.", verb, pg.Name, pg.Title, pg.Version) + p.blockNotes(ctx, call.BotID, pg.Name)), nil
			}),
		}, argString("name"), p.pageWriteChanges),
		p.gated(tools.Tool{
			Name: "page_update", Class: works, Answer: tools.Clean,
			Description: "Change part of one of your pages without sending all of it. edits: [{find, replace}] replaces text (each find must occur exactly once). section + content: replaces what is under a Markdown heading (the heading text, up to the next heading of the same level) or the inside of an HTML element by its id. title renames it. All changes apply together or not at all.",
			InputSchema: tools.Schema(tools.Props{
				"name": tools.Str("The page name."),
				"edits": map[string]any{"type": "array", "description": "Text replacements.", "items": tools.Schema(tools.Props{
					"find":    tools.Str("Exact text that occurs once on the page."),
					"replace": tools.Str("The new text."),
				}, "find", "replace")},
				"section": tools.Str("Heading text (Markdown) or element id (HTML) of the part to replace."),
				"content": tools.Str("New content of that section."),
				"title":   tools.Str("New title (optional)."),
			}, "name"),
			Handler: handler(func(ctx context.Context, call tools.Call, a pageUpdateArgs) (tools.Result, error) {
				at := p.Engine.PlaceOfCall(ctx, call)
				pg, err := p.Pages.Update(ctx, pages.UpdateInput{BotID: call.BotID, Name: a.Name, Title: a.Title, Edits: a.Edits,
					Section: a.Section, SectionContent: a.Content, TurnID: at.Turn, ThreadID: at.Group.ThreadID})
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text(fmt.Sprintf("Updated page %q (version %d).", pg.Name, pg.Version) + p.blockNotes(ctx, call.BotID, pg.Name)), nil
			}),
		}, argString("name"), p.pageUpdateChanges),
		{
			Name: "page_read", Class: reads, Answer: tools.Kept,
			Description: "Read one of your pages as it is now (or an earlier kept version). Without name: list your pages, the newest change first.",
			InputSchema: tools.Schema(tools.Props{
				"name":    tools.Str("The page name."),
				"version": tools.Num("An earlier version number (optional)."),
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
			Name: "page_list", Class: reads, Answer: tools.Kept,
			Description: "List your pages, the newest change first.",
			InputSchema: tools.Schema(tools.Props{}),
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
		p.gated(tools.Tool{
			Name: "page_delete", Title: "Delete page", Class: deletes, Answer: tools.Clean,
			Description: "Delete one of your pages with its history, for good. Cards in the chat then show it as deleted.",
			InputSchema: tools.Schema(tools.Props{"name": tools.Str("The page name.")}, "name"),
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
		}, argString("name"), nil),
	}, tools.Tool{Name: "page_read"}, tools.Props{"name": tools.Str("The page name. Leave it out to list the pages.")})
}

func (p *Provider) ownPage(ctx context.Context, botID, name string) (domain.Page, error) {
	pg, err := p.Store.PageByName(ctx, botID, strings.TrimSpace(name))
	if errors.Is(err, store.ErrNotFound) {
		return pg, fmt.Errorf("you have no page named %q (page_read without name lists your pages)", name)
	}
	return pg, err
}

func (p *Provider) blockNotes(ctx context.Context, botID, page string) string {
	pg, err := p.Store.PageByName(ctx, botID, strings.TrimSpace(page))
	if err != nil {
		return ""
	}
	notes := p.Pages.CheckBlocks(ctx, pg)
	if len(notes) == 0 {
		return ""
	}
	return "\nTo fix on the page:\n- " + strings.Join(notes, "\n- ")
}
