package native

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"acorn/internal/acp"
	"acorn/internal/outside"
	"acorn/internal/runtime"
)

type toolResult struct {
	Text    string
	IsError bool
	Diff    *runtime.Diff
	Locs    []runtime.Location
	Images  []Part
}

func failed(text string) toolResult { return toolResult{Text: text, IsError: true} }

func failure(err error) toolResult { return failed(err.Error()) }

type tool struct {
	def       ToolDef
	kind      string
	server    string
	name      string
	askInLoop bool
	reads     bool
	title     func(args json.RawMessage) string
	run       func(ctx context.Context, args json.RawMessage) toolResult
}

func (t *tool) safely(ctx context.Context, args json.RawMessage) (res toolResult) {
	defer func() {
		if v := recover(); v != nil {
			res = toolResult{Text: fmt.Sprintf("The tool %s broke: %v", t.def.Name, v), IsError: true}
		}
	}()
	return t.run(ctx, args)
}

const maxToolOutput = 30000

func clip(s string) string {
	if len(s) <= maxToolOutput {
		return s
	}
	head := s[:maxToolOutput/2]
	tail := s[len(s)-maxToolOutput/2:]
	return head + fmt.Sprintf("\n\n[… %d characters cut …]\n\n", len(s)-maxToolOutput) + tail
}

type builtins struct {
	sh  acp.Shell
	fs  acp.FSPolicy
	web *http.Client
}

func (b builtins) tools() []*tool {
	return []*tool{
		{
			def: ToolDef{"bash", "Run a shell command (bash) in your home folder on the server. Use it for any command-line work. Output (stdout and stderr) is returned with the exit code; long output is cut in the middle. Each call is a new shell: cd does not carry over, and background processes end when the call returns, so start a server, use it and stop it in one command. Default timeout 120 s, maximum 600 s.",
				json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"The command line to run."},"timeout_seconds":{"type":"integer","description":"Time limit in seconds (default 120, max 600)."}},"required":["command"]}`)},
			kind: "execute", name: "bash", askInLoop: true, title: titled("", "command", ""), run: with(b.bash),
		},
		{
			def: ToolDef{"read_file", "Read a text file. Paths are relative to your home folder. Use offset (1-based line) and limit (lines) for big files.",
				json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["path"]}`)},
			kind: "read", name: "read_file", reads: true, title: titled("Read ", "path", ""), run: with(b.readFile),
		},
		{
			def: ToolDef{"write_file", "Create or overwrite a text file (parent folders are created). Paths are relative to your home folder.",
				json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`)},
			kind: "edit", name: "write_file", askInLoop: true, title: titled("Write ", "path", ""), run: with(b.writeFile),
		},
		{
			def: ToolDef{"edit_file", "Replace text in a file. old_string must match exactly once unless replace_all is true.",
				json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["path","old_string","new_string"]}`)},
			kind: "edit", name: "edit_file", askInLoop: true, title: titled("Edit ", "path", ""), run: with(b.editFile),
		},
		{
			def: ToolDef{"list_dir", "List a folder (default: your home folder).",
				json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)},
			kind: "read", name: "list_dir", reads: true, title: titled("List ", "path", "."), run: with(b.listDir),
		},
		{
			def: ToolDef{"web_fetch", "Fetch a URL with HTTP GET and return its text (HTML is turned into plain text).",
				json.RawMessage(`{"type":"object","properties":{"url":{"type":"string"},"max_chars":{"type":"integer"}},"required":["url"]}`)},
			kind: "fetch", name: "web_fetch", askInLoop: true,
			title: titled("Fetch ", "url", ""), run: with(b.webFetch),
		},
	}
}

func with[T any](run func(context.Context, T) toolResult) func(context.Context, json.RawMessage) toolResult {
	return func(ctx context.Context, args json.RawMessage) toolResult {
		var in T
		if err := json.Unmarshal(args, &in); err != nil {
			return failed("The input does not fit this tool: " + err.Error())
		}
		return run(ctx, in)
	}
}

func titled(verb, key, orElse string) func(json.RawMessage) string {
	return func(args json.RawMessage) string {
		var in map[string]any
		_ = json.Unmarshal(args, &in)
		what, _ := in[key].(string)
		return verb + cmp.Or(what, orElse)
	}
}

func (b builtins) path(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = filepath.Join(b.sh.Dir, rest)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(b.sh.Dir, p)
	}
	return filepath.Clean(p)
}

type bashArgs struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout_seconds"`
}

func (b builtins) bash(ctx context.Context, in bashArgs) toolResult {
	if in.Command == "" {
		return failed("command is required")
	}
	if in.Timeout <= 0 {
		in.Timeout = 120
	}
	return b.shell(ctx, in.Command, time.Duration(min(in.Timeout, 600))*time.Second)
}

type readArgs struct {
	Path   string `json:"path"`
	Offset *int   `json:"offset"`
	Limit  int    `json:"limit"`
}

func (b builtins) readFile(_ context.Context, in readArgs) toolResult {
	p := b.path(in.Path)
	if in.Limit < 1 {
		in.Limit = 2000
	}
	s, err := b.fs.ReadTextFile(p, in.Offset, &in.Limit)
	if err != nil {
		return failure(err)
	}
	return toolResult{Text: clip(s), Locs: []runtime.Location{{Path: p}}}
}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (b builtins) writeFile(_ context.Context, in writeArgs) toolResult {
	if in.Path == "" {
		return failed("path and content are required")
	}
	p := b.path(in.Path)
	old, _ := b.fs.ReadTextFile(p, nil, nil)
	return b.write(p, old, in.Content, fmt.Sprintf("Wrote %d bytes to %s", len(in.Content), p))
}

func (b builtins) write(p, old, text, done string) toolResult {
	if err := b.fs.WriteTextFile(p, text); err != nil {
		return failure(err)
	}
	return toolResult{Text: done, Diff: &runtime.Diff{Path: p, OldText: old, NewText: text}, Locs: []runtime.Location{{Path: p}}}
}

type editArgs struct {
	Path string `json:"path"`
	Old  string `json:"old_string"`
	New  string `json:"new_string"`
	All  bool   `json:"replace_all"`
}

func (b builtins) editFile(_ context.Context, in editArgs) toolResult {
	if in.Path == "" || in.Old == "" {
		return failed("path, old_string and new_string are required")
	}
	p := b.path(in.Path)
	old, err := b.fs.ReadTextFile(p, nil, nil)
	if err != nil {
		return failure(err)
	}
	n := strings.Count(old, in.Old)
	if n == 0 {
		return failed("old_string was not found in " + p)
	}
	if n > 1 && !in.All {
		return failed(fmt.Sprintf("old_string matches %d times; give more context or set replace_all", n))
	}
	return b.write(p, old, strings.ReplaceAll(old, in.Old, in.New), fmt.Sprintf("Edited %s (%d replacement(s))", p, n))
}

type listArgs struct {
	Path string `json:"path"`
}

func (b builtins) listDir(_ context.Context, in listArgs) toolResult {
	real, err := b.fs.Readable(b.path(in.Path))
	if err != nil {
		return failure(err)
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return failure(err)
	}
	var lines []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		} else if fi, err := e.Info(); err == nil {
			name = fmt.Sprintf("%s  (%d bytes)", name, fi.Size())
		}
		lines = append(lines, name)
	}
	if len(lines) == 0 {
		return toolResult{Text: "(empty folder)"}
	}
	sort.Strings(lines)
	return toolResult{Text: clip(strings.Join(lines, "\n"))}
}

type fetchArgs struct {
	URL      string `json:"url"`
	MaxChars int    `json:"max_chars"`
}

func (b builtins) webFetch(ctx context.Context, in fetchArgs) toolResult {
	res := webFetch(ctx, b.web, in.URL, in.MaxChars)
	if !res.IsError {
		res.Text = outside.FenceWithoutMark(in.URL, res.Text)
	}
	return res
}
