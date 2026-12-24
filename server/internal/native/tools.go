package native

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"acorn/internal/acp"
	"acorn/internal/outside"
	"acorn/internal/runtime"
)

// toolResult is what a tool returns to the model.
type toolResult struct {
	Text    string
	IsError bool
	Diff    *runtime.Diff
	Locs    []runtime.Location
	Images  []Part
}

// tool is one callable tool in a session.
type tool struct {
	def    ToolDef
	kind   string // runtime tool kind
	server string // MCP server name ("" for built-in)
	name   string // MCP tool name / built-in name
	// ask means the call needs permission.
	ask   bool
	title func(args json.RawMessage) string
	run   func(ctx context.Context, args json.RawMessage) toolResult
}

const maxToolOutput = 30000

// clip keeps head and tail of long output.
func clip(s string) string {
	if len(s) <= maxToolOutput {
		return s
	}
	head := s[:maxToolOutput/2]
	tail := s[len(s)-maxToolOutput/2:]
	return head + fmt.Sprintf("\n\n[… %d characters cut …]\n\n", len(s)-maxToolOutput) + tail
}

func schema(s string) json.RawMessage { return json.RawMessage(s) }

// builtinTools returns bash, read_file, write_file, edit_file, list_dir,
// web_fetch bound to a work dir.
func builtinTools(workDir string, env []string, fs acp.FSPolicy, httpClient *http.Client, wrap runtime.WrapFunc) []*tool {
	resolve := func(p string) string {
		if p == "" {
			return workDir
		}
		if strings.HasPrefix(p, "~/") {
			p = filepath.Join(workDir, p[2:])
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(workDir, p)
		}
		return filepath.Clean(p)
	}
	argStr := func(args json.RawMessage, key string) string {
		var m map[string]any
		_ = json.Unmarshal(args, &m)
		s, _ := m[key].(string)
		return s
	}
	return []*tool{
		{
			def: ToolDef{Name: "bash", Description: "Run a shell command (bash) in your home folder on the server. Use it for any command-line work. Output (stdout and stderr) is returned with the exit code; long output is cut in the middle. Each call is a new shell: cd does not carry over, and background processes end when the call returns, so start a server, use it and stop it in one command. Default timeout 120 s, maximum 600 s.",
				Schema: schema(`{"type":"object","properties":{"command":{"type":"string","description":"The command line to run."},"timeout_seconds":{"type":"integer","description":"Time limit in seconds (default 120, max 600)."}},"required":["command"]}`)},
			kind: "execute", name: "bash", ask: true,
			title: func(a json.RawMessage) string { return argStr(a, "command") },
			run: func(ctx context.Context, a json.RawMessage) toolResult {
				var in struct {
					Command string `json:"command"`
					Timeout int    `json:"timeout_seconds"`
				}
				if err := json.Unmarshal(a, &in); err != nil || in.Command == "" {
					return toolResult{Text: "command is required", IsError: true}
				}
				if in.Timeout <= 0 {
					in.Timeout = 120
				}
				if in.Timeout > 600 {
					in.Timeout = 600
				}
				return runShell(ctx, workDir, env, in.Command, time.Duration(in.Timeout)*time.Second, wrap)
			},
		},
		{
			def: ToolDef{Name: "read_file", Description: "Read a text file. Paths are relative to your home folder. Use offset (1-based line) and limit (lines) for big files.",
				Schema: schema(`{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["path"]}`)},
			kind: "read", name: "read_file",
			title: func(a json.RawMessage) string { return "Read " + argStr(a, "path") },
			run: func(ctx context.Context, a json.RawMessage) toolResult {
				var in struct {
					Path   string `json:"path"`
					Offset *int   `json:"offset"`
					Limit  *int   `json:"limit"`
				}
				_ = json.Unmarshal(a, &in)
				p := resolve(in.Path)
				if in.Limit == nil {
					l := 2000
					in.Limit = &l
				}
				s, err := fs.ReadTextFile(p, in.Offset, in.Limit)
				if err != nil {
					return toolResult{Text: err.Error(), IsError: true}
				}
				return toolResult{Text: clip(s), Locs: []runtime.Location{{Path: p}}}
			},
		},
		{
			def: ToolDef{Name: "write_file", Description: "Create or overwrite a text file (parent folders are created). Paths are relative to your home folder.",
				Schema: schema(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`)},
			kind: "edit", name: "write_file", ask: true,
			title: func(a json.RawMessage) string { return "Write " + argStr(a, "path") },
			run: func(ctx context.Context, a json.RawMessage) toolResult {
				var in struct {
					Path    string `json:"path"`
					Content string `json:"content"`
				}
				if err := json.Unmarshal(a, &in); err != nil || in.Path == "" {
					return toolResult{Text: "path and content are required", IsError: true}
				}
				p := resolve(in.Path)
				old, _ := os.ReadFile(p)
				if err := fs.WriteTextFile(p, in.Content); err != nil {
					return toolResult{Text: err.Error(), IsError: true}
				}
				return toolResult{Text: fmt.Sprintf("Wrote %d bytes to %s", len(in.Content), p), Diff: &runtime.Diff{Path: p, OldText: string(old), NewText: in.Content}, Locs: []runtime.Location{{Path: p}}}
			},
		},
		{
			def: ToolDef{Name: "edit_file", Description: "Replace text in a file. old_string must match exactly once unless replace_all is true.",
				Schema: schema(`{"type":"object","properties":{"path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["path","old_string","new_string"]}`)},
			kind: "edit", name: "edit_file", ask: true,
			title: func(a json.RawMessage) string { return "Edit " + argStr(a, "path") },
			run: func(ctx context.Context, a json.RawMessage) toolResult {
				var in struct {
					Path       string `json:"path"`
					Old        string `json:"old_string"`
					New        string `json:"new_string"`
					ReplaceAll bool   `json:"replace_all"`
				}
				if err := json.Unmarshal(a, &in); err != nil || in.Path == "" || in.Old == "" {
					return toolResult{Text: "path, old_string and new_string are required", IsError: true}
				}
				p := resolve(in.Path)
				old, err := fs.ReadTextFile(p, nil, nil)
				if err != nil {
					return toolResult{Text: err.Error(), IsError: true}
				}
				n := strings.Count(old, in.Old)
				if n == 0 {
					return toolResult{Text: "old_string was not found in " + p, IsError: true}
				}
				if n > 1 && !in.ReplaceAll {
					return toolResult{Text: fmt.Sprintf("old_string matches %d times; give more context or set replace_all", n), IsError: true}
				}
				updated := strings.Replace(old, in.Old, in.New, map[bool]int{true: -1, false: 1}[in.ReplaceAll])
				if err := fs.WriteTextFile(p, updated); err != nil {
					return toolResult{Text: err.Error(), IsError: true}
				}
				return toolResult{Text: fmt.Sprintf("Edited %s (%d replacement(s))", p, map[bool]int{true: n, false: 1}[in.ReplaceAll]), Diff: &runtime.Diff{Path: p, OldText: old, NewText: updated}, Locs: []runtime.Location{{Path: p}}}
			},
		},
		{
			def: ToolDef{Name: "list_dir", Description: "List a folder (default: your home folder).",
				Schema: schema(`{"type":"object","properties":{"path":{"type":"string"}}}`)},
			kind: "read", name: "list_dir",
			title: func(a json.RawMessage) string { return "List " + firstOf(argStr(a, "path"), ".") },
			run: func(ctx context.Context, a json.RawMessage) toolResult {
				p := resolve(argStr(a, "path"))
				entries, err := os.ReadDir(p)
				if err != nil {
					return toolResult{Text: err.Error(), IsError: true}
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
				sort.Strings(lines)
				if len(lines) == 0 {
					return toolResult{Text: "(empty folder)"}
				}
				return toolResult{Text: clip(strings.Join(lines, "\n"))}
			},
		},
		{
			def: ToolDef{Name: "web_fetch", Description: "Fetch a URL with HTTP GET and return its text (HTML is turned into plain text).",
				Schema: schema(`{"type":"object","properties":{"url":{"type":"string"},"max_chars":{"type":"integer"}},"required":["url"]}`)},
			kind: "fetch", name: "web_fetch", ask: true, // an address can carry data out
			title: func(a json.RawMessage) string { return "Fetch " + argStr(a, "url") },
			run: func(ctx context.Context, a json.RawMessage) toolResult {
				var in struct {
					URL      string `json:"url"`
					MaxChars int    `json:"max_chars"`
				}
				_ = json.Unmarshal(a, &in)
				res := webFetch(ctx, httpClient, in.URL, in.MaxChars)
				if !res.IsError {
					// The engine sees the call and marks the turn.
					res.Text = outside.Wrap(ctx, outside.Source{Kind: "web", Label: in.URL}, res.Text)
				}
				return res
			},
		},
	}
}

func runShell(ctx context.Context, dir string, env []string, command string, timeout time.Duration, wrap runtime.WrapFunc) toolResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	name, args := wrap.Apply(shell, []string{"-c", command})
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return toolResult{Text: err.Error(), IsError: true}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		err = <-done
		msg := "timed out"
		if ctx.Err() == context.Canceled {
			msg = "cancelled"
		}
		return toolResult{Text: clip(out.String()) + "\n[command " + msg + "]", IsError: true}
	}
	text := clip(out.String())
	if err != nil {
		code := -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return toolResult{Text: fmt.Sprintf("%s\n[exit code %d]", text, code), IsError: true}
	}
	if strings.TrimSpace(text) == "" {
		text = "(no output, exit code 0)"
	}
	return toolResult{Text: text}
}

var (
	reScript = regexp.MustCompile(`(?is)<(script|style|noscript|svg)[^>]*>.*?</(script|style|noscript|svg)>`)
	reBlock  = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6]|section|article|header|footer|ul|ol|table|pre)[^>]*>`)
	reTag    = regexp.MustCompile(`<[^>]+>`)
	reSpaces = regexp.MustCompile(`[ \t]+`)
	reLines  = regexp.MustCompile(`\n\s*\n+`)
)

func htmlToText(s string) string {
	s = reScript.ReplaceAllString(s, "")
	s = reBlock.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = reSpaces.ReplaceAllString(s, " ")
	s = reLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func webFetch(ctx context.Context, client *http.Client, url string, max int) toolResult {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return toolResult{Text: "url must start with http:// or https://", IsError: true}
	}
	if max <= 0 || max > 100000 {
		max = 50000
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return toolResult{Text: err.Error(), IsError: true}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Acorn)")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return toolResult{Text: err.Error(), IsError: true}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	text := string(b)
	if strings.Contains(resp.Header.Get("Content-Type"), "html") || strings.Contains(strings.ToLower(text[:min(len(text), 500)]), "<html") {
		text = htmlToText(text)
	}
	if len(text) > max {
		text = text[:max] + "\n[… cut]"
	}
	res := toolResult{Text: fmt.Sprintf("HTTP %d %s\n\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), text)}
	if resp.StatusCode >= 400 {
		res.IsError = true
	}
	return res
}
