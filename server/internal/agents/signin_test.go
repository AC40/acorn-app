package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rt "acorn/internal/runtime"
)

const explanation = "This client is no longer supported for Gemini Code Assist for individuals. To continue using Gemini, please migrate."

// moodyRig is an installed codex-acp whose sign-in file is old and whose
// program can be told to refuse a method.
type moodyRig struct {
	*updateRig
	dir string
}

// moodyAgent answers a method with the JSON-RPC error in the file of the
// method's name in dir, when there is one. It offers the mode that Codex needs
// while its tool calls do not come to Acorn.
func moodyAgent(dir string) string {
	return `#!/bin/sh
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  what=other; result='{}'
  case "$line" in
  *'"initialize"'*) result='{"protocolVersion":1,"agentCapabilities":{}}' ;;
  *'"session/new"'*) what=open; result='{"sessionId":"s1","modes":{"currentModeId":"auto","availableModes":[{"id":"auto","name":"Auto"},{"id":"read-only","name":"Read only"}]}}' ;;
  *'"session/prompt"'*) what=prompt; result='{"stopReason":"end_turn"}' ;;
  esac
  [ -n "$id" ] || continue
  if [ -f "` + dir + `/$what" ]; then
    echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"error\":$(cat "` + dir + `/$what")}"
  else
    echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":$result}"
  fi
done
`
}

func newMoodyRig(t *testing.T) *moodyRig {
	r := &moodyRig{newUpdateRig(t), t.TempDir()}
	r.id = "codex-acp"
	r.credWritten(time.Now().Add(-time.Hour))
	r.release("1.0.0", moodyAgent(r.dir))
	r.installNow()
	return r
}

// credWritten puts the sign-in file there as of a time.
func (r *moodyRig) credWritten(at time.Time) {
	cred := filepath.Join(r.AgentHome(), ".codex", "auth.json")
	os.MkdirAll(filepath.Dir(cred), 0o755)
	if err := os.WriteFile(cred, []byte(`{"x":1}`), 0o600); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chtimes(cred, at, at); err != nil {
		r.t.Fatal(err)
	}
}

func (r *moodyRig) refuse(what, rpcError string) {
	if err := os.WriteFile(filepath.Join(r.dir, what), []byte(rpcError), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *moodyRig) accept(what string) { os.Remove(filepath.Join(r.dir, what)) }

func (r *moodyRig) open() (rt.Runtime, error) {
	bot, err := r.Factory().New(rt.Brain{Kind: "acp", AgentID: r.id})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { bot.Close() })
	_, _, err = bot.Open(context.Background(), rt.SessionConfig{BotID: "b", WorkDir: r.t.TempDir(), Env: map[string]string{"HOME": r.t.TempDir()}}, nullHost{})
	return bot, err
}

func say(text string) rt.PromptRequest {
	return rt.PromptRequest{Content: []rt.ContentBlock{{Type: "text", Text: text}}}
}

const bareRefusal = `{"code":-32000,"message":"Authentication required"}`

// Agents rewrite their credential file when they renew a token. That file is
// newer than the last good check, and still an account that the agent refuses
// afterwards is not signed in.
func TestRefusedAccountStaysSignedOut(t *testing.T) {
	for _, step := range []string{"probe", "open", "prompt"} {
		t.Run(step, func(t *testing.T) {
			r := newMoodyRig(t)
			bot, err := r.open()
			if err != nil {
				t.Fatal(err)
			}
			if i := r.info(); i.Auth != "ok" || !i.Ready {
				t.Fatalf("before: %+v", i)
			}
			r.credWritten(time.Now())
			want := "isn't signed in"
			switch step {
			case "probe":
				want = "needs sign-in"
				r.refuse("open", bareRefusal)
				_, err = r.probe(context.Background(), r.id)
			case "open":
				r.refuse("open", bareRefusal)
				_, err = r.open()
			case "prompt":
				r.refuse("prompt", bareRefusal)
				_, err = bot.Prompt(context.Background(), say("hi"))
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v", err)
			}
			if i := r.info(); i.Auth != "required" || i.Ready {
				t.Errorf("after the refusal: auth %q, ready %v", i.Auth, i.Ready)
			}
			r.credWritten(time.Now().Add(time.Minute)) // a sign-in outside Acorn
			if i := r.info(); i.Auth != "ok" {
				t.Errorf("after a new sign-in: auth %q", i.Auth)
			}
		})
	}
}

func TestRefusalShowsWhatTheAgentSaysNow(t *testing.T) {
	r := newMoodyRig(t)
	bot, err := r.open()
	if err != nil {
		t.Fatal(err)
	}
	r.refuse("prompt", `{"code":-32000,"message":"`+explanation+`"}`)
	if _, err := bot.Prompt(context.Background(), say("hi")); err == nil || !strings.Contains(err.Error(), "won't start: "+explanation) {
		t.Errorf("the explanation is lost: %v", err)
	}
	if i := r.info(); i.LastError == nil || !strings.Contains(*i.LastError, explanation) {
		t.Errorf("last error %v", i.LastError)
	}

	r.refuse("open", `{"code":-32603,"message":"The model list could not be read from the disk, because the disk of this computer is full."}`)
	_, _ = r.probe(context.Background(), r.id)
	r.refuse("prompt", bareRefusal)
	if _, err := bot.Prompt(context.Background(), say("hi")); err == nil || strings.Contains(err.Error(), "disk") {
		t.Errorf("a refusal shows the text of another failure: %v", err)
	}

	r.accept("open")
	if _, err := r.open(); err != nil {
		t.Fatal(err)
	}
	if i := r.info(); i.LastError != nil || !i.Ready {
		t.Errorf("after a session opened: %+v", i)
	}
}

// Nothing on disk says whether an agent without a known credential file
// (Antigravity) is signed in. It is ready once a bot opened a session with it,
// and the check at the start of the server leaves it alone then.
func TestOpenedSessionMarksAgentReady(t *testing.T) {
	r := &moodyRig{newUpdateRig(t), t.TempDir()}
	r.release("1.0.0", "")
	program := filepath.Join(r.agentDir(r.id), "v-1.0.0", "agent")
	os.MkdirAll(filepath.Dir(program), 0o755)
	os.WriteFile(program, []byte(moodyAgent(r.dir)), 0o755)
	if err := r.writeInstall(install{ID: r.id, Version: "1.0.0", Type: "binary", Command: program}); err != nil {
		t.Fatal(err)
	}
	if i := r.info(); !i.Installed || i.Ready || i.Auth != "unknown" {
		t.Fatalf("before: %+v", i)
	}
	if _, err := r.open(); err != nil {
		t.Fatal(err)
	}
	if i := r.info(); !i.Ready || i.Auth != "ok" {
		t.Fatalf("after opening a session: %+v", i)
	}
	r.refuse("open", bareRefusal) // a probe would hear this
	r.CheckInstalled(context.Background())
	if i := r.info(); !i.Ready {
		t.Fatalf("after the startup check: %+v", i)
	}
}

func TestSessionWithoutAHomeIsRefused(t *testing.T) {
	r := newMoodyRig(t)
	bot, err := r.Factory().New(rt.Brain{Kind: "acp", AgentID: r.id})
	if err != nil {
		t.Fatal(err)
	}
	defer bot.Close()
	if _, _, err := bot.Open(context.Background(), rt.SessionConfig{BotID: "b", WorkDir: t.TempDir()}, nullHost{}); err == nil {
		t.Fatal("a bot runs in the home of the operator")
	}
}
