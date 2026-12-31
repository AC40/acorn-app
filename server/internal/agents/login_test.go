package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

func program(t *testing.T, script string) string {
	path := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoginFlowPasteCode(t *testing.T) {
	script := filepath.Join(t.TempDir(), "login.sh")
	os.WriteFile(script, []byte(`#!/bin/sh
printf '\033[1mOpening browser…\033[0m\r\n'
printf 'If the browser did not open, visit:\r\nhttps://example.com/oauth/authorize?code=true&client_id=abc\r\n'
printf 'Paste code here if prompted > '
read line
if [ "$line" = "good-code" ]; then echo "Login successful"; exit 0; fi
echo "Invalid code"; exit 1
`), 0o755)
	var mu sync.Mutex
	var updates []domain.LoginFlow
	done := make(chan domain.LoginFlow, 1)
	p := newLogin("x", loginSpec{Command: script, Env: os.Environ()}, func(f domain.LoginFlow) {
		mu.Lock()
		updates = append(updates, f)
		mu.Unlock()
	}, func(f domain.LoginFlow) { done <- f })
	if err := p.start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return p.snapshot().NeedsInput })
	f := p.snapshot()
	if f.State != domain.LoginWaitingUser || f.URL == nil || *f.URL != "https://example.com/oauth/authorize?code=true&client_id=abc" || f.UserCode != nil {
		t.Fatalf("%+v", f)
	}
	if !strings.Contains(*f.InputPrompt, "Paste code here") || strings.Contains(f.Output, "\x1b") {
		t.Errorf("prompt %q output %q", *f.InputPrompt, f.Output)
	}
	if err := p.input("good-code"); err != nil {
		t.Fatal(err)
	}
	select {
	case f = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("flow did not end")
	}
	if f.State != domain.LoginSucceeded {
		t.Fatalf("%+v", f)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(updates) < 2 || updates[len(updates)-1].State != domain.LoginSucceeded {
		t.Errorf("updates: %d", len(updates))
	}
}

func TestLoginFlowDeviceCodeAndCancel(t *testing.T) {
	script := filepath.Join(t.TempDir(), "login.sh")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "1. Open this link in your browser and sign in to your account"
echo "   https://auth.openai.com/codex/device"
echo "2. Enter this one-time code (expires in 15 minutes)"
echo "   6Y6U-QPXNL"
sleep 60
`), 0o755)
	p := newLogin("x", loginSpec{Command: script, Env: os.Environ()}, nil, nil)
	if err := p.start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return p.snapshot().UserCode != nil })
	f := p.snapshot()
	if *f.URL != "https://auth.openai.com/codex/device" || *f.UserCode != "6Y6U-QPXNL" || f.NeedsInput {
		t.Fatalf("%+v", f)
	}
	p.finish(domain.LoginCancelled, "cancelled")
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("process not stopped")
	}
	if p.snapshot().State != domain.LoginCancelled {
		t.Fatal(p.snapshot().State)
	}
}

func TestLoginMessageNamesTheCodeInAnyOrder(t *testing.T) {
	const link, code = "echo https://x.example/device\n", "echo 'Your code: ABCD-1234'\n"
	const next = "read next\n"
	named := "Open the link and enter the code ABCD-1234."
	for name, c := range map[string]struct {
		script string
		steps  []string
	}{
		"the link first":        {link + next + code, []string{"Open the link and sign in.", named}},
		"the code first":        {code + next + link, []string{"", named}},
		"both at once":          {"printf 'https://x.example/device\\nYour code: ABCD-1234\\n'\n", []string{named}},
		"the code in two parts": {link + "printf 'Your code: ABCD-12'\nstty -echo\n" + next + "echo 34\n", []string{"Open the link and sign in.", named}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var sent atomic.Pointer[domain.LoginFlow]
			p := newLogin("x", loginSpec{Command: program(t, c.script+"sleep 60\n"), Env: os.Environ()}, func(f domain.LoginFlow) { sent.Store(&f) }, nil)
			p.checkEvery = 10 * time.Millisecond
			if err := p.start(); err != nil {
				t.Fatal(err)
			}
			defer p.finish(domain.LoginCancelled, "")
			for i, want := range c.steps {
				if i > 0 {
					if _, err := p.ptmx.Write([]byte("\n")); err != nil {
						t.Fatal(err)
					}
				}
				waitFor(t, func() bool { f := sent.Load(); return f != nil && f.Output != "" && domain.Deref(f.Message) == want })
			}
			if f := sent.Load(); f.State != domain.LoginWaitingUser || domain.Deref(f.UserCode) != "ABCD-1234" || f.NeedsInput {
				t.Fatalf("the app got %+v", f)
			}
		})
	}
}

func TestLoginFlowCheckFile(t *testing.T) {
	home := t.TempDir()
	cred := filepath.Join(home, "creds.json")
	script := filepath.Join(t.TempDir(), "login.sh")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "Please visit https://accounts.google.com/o/oauth2/v2/auth?x=1"
echo "Enter the authorization code:"
read line
echo '{"t":1}' > "`+cred+`"
sleep 60
`), 0o755)
	done := make(chan domain.LoginFlow, 1)
	p := newLogin("x", loginSpec{Command: script, Env: os.Environ(), Check: func() bool { _, err := os.Stat(cred); return err == nil }}, nil, func(f domain.LoginFlow) { done <- f })
	p.checkEvery, p.grace = 10*time.Millisecond, 10*time.Millisecond
	if err := p.start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return p.snapshot().NeedsInput })
	p.input("abc")
	select {
	case f := <-done:
		if f.State != domain.LoginSucceeded {
			t.Fatalf("%+v", f)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("not detected")
	}
}

func TestCredChangedIgnoresOldFile(t *testing.T) {
	home := t.TempDir()
	cred := filepath.Join(home, ".claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(cred), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cred, []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check := profiles["claude-acp"].credChanged(home)
	if check() {
		t.Fatal("an existing sign-in counted as a new one")
	}
	if err := os.WriteFile(cred, []byte(`{"new":"signed in"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !check() {
		t.Fatal("a new sign-in was not seen")
	}
}

func TestWaitingLoginIsQuiet(t *testing.T) {
	var sent atomic.Int32
	var last atomic.Pointer[domain.LoginFlow]
	p := newLogin("x", loginSpec{Command: program(t, "echo https://example.com/login\nsleep 0.1\necho 'Paste code here'\nsleep 60\n"), Env: os.Environ()},
		func(f domain.LoginFlow) { sent.Add(1); last.Store(&f) }, nil)
	p.checkEvery = 10 * time.Millisecond
	if err := p.start(); err != nil {
		t.Fatal(err)
	}
	defer p.finish(domain.LoginCancelled, "")
	waitFor(t, func() bool { f := last.Load(); return f != nil && f.NeedsInput })
	before := sent.Load()
	time.Sleep(400 * time.Millisecond)
	if n := sent.Load() - before; n != 0 {
		t.Fatalf("%d updates without a change", n)
	}
}

func TestFailedLoginSaysWhy(t *testing.T) {
	var slow sync.Once
	done := make(chan domain.LoginFlow, 1)
	p := newLogin("x", loginSpec{Command: program(t, "echo Hello\nsleep 0.1\necho 'This account has no plan.'\nexit 3\n"), Env: os.Environ()},
		func(domain.LoginFlow) { slow.Do(func() { time.Sleep(500 * time.Millisecond) }) },
		func(f domain.LoginFlow) { done <- f })
	if err := p.start(); err != nil {
		t.Fatal(err)
	}
	if f := <-done; f.State != domain.LoginFailed || !strings.Contains(*f.Message, "This account has no plan.") {
		t.Fatalf("%+v", f)
	}
}

func TestNewLoginReplacesTheOldOne(t *testing.T) {
	l := &logins{flows: map[string]*loginProc{}}
	defer l.close()
	spec := loginSpec{Command: program(t, "sleep 60\n"), Env: os.Environ()}
	var flows []*loginProc
	for _, agent := range []string{"a", "b", "a"} {
		p, err := l.start(agent, spec, nil)
		if err != nil {
			t.Fatal(err)
		}
		flows = append(flows, p)
	}
	for i, ended := range []bool{true, false, false} {
		if f := flows[i].snapshot(); f.Done() != ended {
			t.Errorf("flow %d: %s", i, f.State)
		}
	}
}

func TestLoginCommand(t *testing.T) {
	terminal := func(id string, args ...string) acp.AuthMethod {
		return acp.AuthMethod{ID: id, Name: id, Type: "terminal", Args: args}
	}
	browser := acp.AuthMethod{ID: "browser", Name: "Browser"}
	s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, agent, method string
		methods             []acp.AuthMethod
		want                string
	}{
		{"the first terminal method", "x", "", []acp.AuthMethod{browser, terminal("one", "one"), terminal("two", "two")}, "acp one"},
		{"the one the profile likes", claudeAgent, "", []acp.AuthMethod{terminal("console", "--console"), terminal("sub", "--claudeai")}, "acp --claudeai"},
		{"the one that was asked for", claudeAgent, "console", []acp.AuthMethod{terminal("console", "--console"), terminal("sub", "--claudeai")}, "acp --console"},
		{"the command of the profile", "cursor", "", []acp.AuthMethod{terminal("one", "one")}, "login"},
		{"the command of the profile for a browser method", "cursor", "browser", []acp.AuthMethod{browser}, "login"},
		{"a terminal method before the profile", "cursor", "one", []acp.AuthMethod{terminal("one", "one")}, "acp one"},
		{"no way to sign in", "x", "", []acp.AuthMethod{browser}, "login_unsupported"},
		{"a method that needs a browser here", "x", "browser", []acp.AuthMethod{browser}, "login_unsupported"},
		{"an unknown method", "x", "nope", []acp.AuthMethod{browser}, "login_method_not_found"},
	} {
		spec, err := s.loginSpec(&install{ID: c.agent, Command: "/bin/agent", Args: []string{"acp"}}, c.method, c.methods)
		got := ""
		if err != nil {
			got = err.(*runtime.Problem).Code
		} else {
			got = strings.Join(spec.Args, " ")
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestOnlyRunnableSignInsAreOffered(t *testing.T) {
	browser := func(id string) acp.AuthMethod { return acp.AuthMethod{ID: id, Name: id} }
	terminal := func(id string, args ...string) acp.AuthMethod {
		return acp.AuthMethod{ID: id, Name: id, Type: "terminal", Args: args}
	}
	for _, c := range []struct {
		name, agent string
		methods     []acp.AuthMethod
		want        string
	}{
		{"Antigravity runs its Google sign-in in the terminal", "antigravity-acp", []acp.AuthMethod{browser("oauth-personal"),
			browser("gemini-api-key"), browser("agent-platform"), terminal("terminal-login", "--login")}, "terminal-login"},
		{"the account comes first", claudeAgent, []acp.AuthMethod{terminal("console", "--console"), terminal("sub", "--claudeai")}, "sub console"},
		{"one command of the profile is one way", "codex-acp", []acp.AuthMethod{browser("openai-api-key"), browser("chatgpt")}, "chatgpt"},
		{"nothing that can run", "x", []acp.AuthMethod{browser("browser")}, ""},
	} {
		var got []string
		for _, m := range profiles[c.agent].runnableMethods(c.methods) {
			got = append(got, m.ID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGeminiSignInAndOut(t *testing.T) {
	r := newUpdateRig(t)
	r.id = "gemini"
	r.release("1.0.0", goodAgent)
	r.installNow()
	home := filepath.Join(r.AgentHome(), ".gemini")
	os.MkdirAll(home, 0o755)
	creds := filepath.Join(home, "oauth_creds.json")
	os.WriteFile(creds, []byte(`{"x":1}`), 0o600)
	if err := r.Logout(context.Background(), r.id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(creds); !os.IsNotExist(err) || r.info().Auth != "required" {
		t.Errorf("signed out: file %v, auth %s", err, r.info().Auth)
	}
	os.RemoveAll(home)
	os.WriteFile(home, nil, 0o600)
	if _, err := r.StartLogin(context.Background(), r.id, ""); err == nil || !strings.Contains(err.Error(), "Could not start the sign-in") {
		t.Errorf("a sign-in without its settings: %v", err)
	}
}
