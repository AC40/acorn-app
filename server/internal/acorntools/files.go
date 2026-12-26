package acorntools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/threads"
	"acorn/internal/tools"
)

// Limits of attach_file.
const (
	maxAttachFiles = 10
	maxAttachMB    = 100
)

// attachTool sends files into the thread.
func (p *Provider) attachTool(pages bool) tools.Tool {
	hint := ""
	if pages {
		hint = " For a document you keep up to date, use a page (page_write) instead."
	}
	type attachArgs struct {
		Path    string   `json:"path"`
		Paths   []string `json:"paths"`
		Caption string   `json:"caption"`
	}
	return tools.Tool{
		Name: "attach_file", Class: works, Answer: tools.Clean,
		Description: fmt.Sprintf("Send files from your home folder or the shared folder into the chat, so the user sees them in the conversation: pictures show inline, PDFs and text files get a preview, other files a download. Give path (or paths, at most %d, each at most %d MB) and an optional one-line caption. The chat keeps a copy of each file as it is now: later changes to the file do not change what was sent. Read a file you did not make before you send it.", maxAttachFiles, maxAttachMB) + hint,
		InputSchema: tools.Schema(tools.Props{
			"path":    tools.Str("A file path: absolute, ~/…, or relative to your home folder."),
			"paths":   tools.List("Several file paths at once."),
			"caption": tools.Str("A short line shown with the files (optional)."),
		}),
		Handler: handler(func(ctx context.Context, call tools.Call, a attachArgs) (tools.Result, error) {
			paths := a.Paths
			if a.Path != "" {
				paths = append([]string{a.Path}, paths...)
			}
			if len(paths) == 0 {
				return tools.Result{}, errors.New("give path (or paths)")
			}
			if len(paths) > maxAttachFiles {
				return tools.Result{}, fmt.Errorf("at most %d files at a time", maxAttachFiles)
			}
			// In a group the files go to the group's thread.
			bot, at, err := p.callBot(ctx, call)
			if err != nil {
				return tools.Result{}, err
			}
			sent, err := p.sendFiles(ctx, bot, paths, strings.TrimSpace(a.Caption), at.Turn)
			if err != nil {
				return tools.Result{}, err
			}
			names := make([]string, len(sent))
			for i, f := range sent {
				names[i] = fmt.Sprintf("%s (%s)", f.Name, domain.SizeText(f.Size))
			}
			return tools.Text("Sent to the chat: " + strings.Join(names, ", ") + "."), nil
		}),
	}
}

// sendFiles copies files of a bot into uploads and puts them into its
// thread as one files item. Nothing is sent when one path is refused.
func (p *Provider) sendFiles(ctx context.Context, bot domain.Bot, paths []string, caption, turnID string) ([]domain.SentFile, error) {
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
		if fi.Size() > maxAttachMB<<20 {
			return nil, fmt.Errorf("%s is %s; at most %d MB can be sent", ph, domain.SizeText(fi.Size()), maxAttachMB)
		}
		srcs = append(srcs, src{rootName, rel, root})
	}
	var out []domain.SentFile
	for _, s := range srcs {
		f, _, err := s.r.Open(s.rel)
		if err != nil {
			return nil, err
		}
		up, err := p.Files.SaveUpload(f.Name(), f, maxAttachMB<<20)
		f.Close()
		if err != nil {
			return nil, err
		}
		if err := p.Store.CreateUpload(ctx, up); err != nil {
			_ = p.Files.DropUpload(up.ID) // the error above says more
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
	if err := p.Threads.Create(ctx, it); err != nil {
		return nil, err
	}
	return out, nil
}
