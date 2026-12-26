package native

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// An answer that ends in the middle of a tool call: the call fails, what goes
// out of the runtime is JSON, and the bot goes on.
func TestToolCallCutOff(t *testing.T) {
	f := &fakeAPI{t: t}
	f.replies = append(f.replies, toolReply("t1", "write_file", `{"path":"a.txt","content":"hal`, "max_tokens"), f.sse("anthropic_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h)
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	for _, e := range h.events {
		if tc, ok := e.(runtime.ToolCall); ok {
			calls++
			if len(tc.Input) > 0 && !json.Valid(tc.Input) {
				t.Errorf("no JSON: %s", tc.Input)
			}
		}
	}
	if calls == 0 || len(f.bodies) != 2 || !strings.Contains(mustJSON(f.bodies[1]["messages"]), "cut off") {
		t.Errorf("%d calls, bodies %v", calls, f.bodies)
	}
}

func TestToolFaultsStayInTheCall(t *testing.T) {
	broken := &tool{def: ToolDef{Name: "x"}, run: func(context.Context, json.RawMessage) toolResult { panic("boom") }}
	if r := broken.safely(context.Background(), nil); !r.IsError || !strings.Contains(r.Text, "boom") {
		t.Errorf("%+v", r)
	}
	work, outside := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(outside, "master.key"), []byte("k"), 0o600)
	os.Symlink(outside, filepath.Join(work, "shared"))
	os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\ntwo\n"), 0o644)
	by := map[string]*tool{}
	for _, tl := range (builtins{sh: acp.Shell{Dir: work, Env: os.Environ()}, fs: acp.NewFSPolicy(work), web: http.DefaultClient}).tools() {
		by[tl.def.Name] = tl
	}
	ctx := context.Background()
	if r := by["read_file"].run(ctx, json.RawMessage(`{"path":"a.txt","limit":-1}`)); r.IsError || !strings.Contains(r.Text, "two") {
		t.Errorf("limit -1: %+v", r)
	}
	if r := by["list_dir"].run(ctx, json.RawMessage(`{"path":"shared"}`)); !r.IsError || strings.Contains(r.Text, "master.key") {
		t.Errorf("listed a folder outside: %+v", r)
	}
	if r := by["write_file"].run(ctx, json.RawMessage(`{"path":"shared/master.key","content":"x"}`)); !r.IsError || r.Diff != nil {
		t.Errorf("wrote outside: %+v", r)
	}
}

// Much output takes little memory, and a program that left its group does not
// hold the call.
func TestShellOutput(t *testing.T) {
	b := &cutBuffer{}
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(b, "line %d %s\n", i, strings.Repeat("x", 100))
	}
	if s := b.String(); !strings.HasPrefix(s, "line 0 ") || !strings.Contains(s, "line 4999 ") || !strings.Contains(s, "characters cut") || len(s) > maxToolOutput+100 || cap(b.tail) > 10*maxToolOutput {
		t.Errorf("%d characters", len(s))
	}
	short := &cutBuffer{}
	fmt.Fprint(short, strings.Repeat("a", halfOutput+10))
	if short.String() != strings.Repeat("a", halfOutput+10) {
		t.Error("short output was changed")
	}
	start := time.Now()
	r := builtins{sh: acp.Shell{Dir: t.TempDir(), Env: os.Environ()}}.shell(context.Background(), "setsid sleep 20 & echo started", 15*time.Second)
	if r.IsError || !strings.Contains(r.Text, "started") || time.Since(start) > 10*time.Second {
		t.Errorf("after %s: %+v", time.Since(start), r)
	}
}

func TestBuiltinTools(t *testing.T) {
	work := t.TempDir()
	tools := builtins{sh: acp.Shell{Dir: work, Env: os.Environ()}, fs: acp.NewFSPolicy(work), web: http.DefaultClient}.tools()
	by := map[string]*tool{}
	for _, tl := range tools {
		by[tl.def.Name] = tl
	}
	ctx := context.Background()
	if r := by["write_file"].run(ctx, json.RawMessage(`{"path":"d/x.txt","content":"one two two"}`)); r.IsError {
		t.Fatal(r.Text)
	}
	if r := by["edit_file"].run(ctx, json.RawMessage(`{"path":"d/x.txt","old_string":"two","new_string":"3"}`)); !r.IsError {
		t.Error("ambiguous edit allowed")
	}
	if r := by["edit_file"].run(ctx, json.RawMessage(`{"path":"d/x.txt","old_string":"two","new_string":"3","replace_all":true}`)); r.IsError || r.Diff.NewText != "one 3 3" {
		t.Errorf("%+v", r)
	}
	if r := by["read_file"].run(ctx, json.RawMessage(`{"path":"/etc/passwd"}`)); !r.IsError {
		t.Error("read outside work dir allowed")
	}
	if r := by["read_file"].run(ctx, json.RawMessage(`{"path":"~//d/x.txt"}`)); r.Text != "one 3 3" {
		t.Errorf("a path from the home folder: %+v", r)
	}
	if r := by["list_dir"].run(ctx, json.RawMessage(`{}`)); !strings.Contains(r.Text, "d/") {
		t.Error(r.Text)
	}
	if r := by["bash"].run(ctx, json.RawMessage(`{"command":"exit 3"}`)); !r.IsError || !strings.Contains(r.Text, "exit code 3") {
		t.Error(r.Text)
	}
	if r := by["bash"].run(ctx, json.RawMessage(`{"command":"sleep 5","timeout_seconds":1}`)); !r.IsError || !strings.Contains(r.Text, "timed out") {
		t.Error(r.Text)
	}
	if r := by["read_file"].run(ctx, json.RawMessage(`{"path":5}`)); !r.IsError || !strings.Contains(r.Text, "does not fit") {
		t.Error(r.Text)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><script>x()</script></head><body><h1>Title</h1><p>Hello &amp; welcome</p></body></html>`))
	}))
	defer page.Close()
	if r := by["web_fetch"].run(ctx, json.RawMessage(`{"url":"`+page.URL+`"}`)); r.IsError || !strings.Contains(r.Text, "Hello & welcome") || strings.Contains(r.Text, "x()") {
		t.Error(r.Text)
	}
}
