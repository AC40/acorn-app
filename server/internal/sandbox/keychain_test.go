package sandbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func testLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

func pid() string { return strconv.Itoa(os.Getpid()) }

// fakeSecurity keeps one item in a file, like the keychain does for Claude
// Code, and one of another program that a bot must never get.
func fakeSecurity(t *testing.T, item string) (prog, store string) {
	dir := t.TempDir()
	store = filepath.Join(dir, "item")
	if item != "" {
		write(t, store, item)
	}
	prog = filepath.Join(dir, "security")
	script := `#!/bin/bash
echo "$@" >> '` + dir + `/calls'
if [ "$1" = -i ]; then read -r line; eval "set -- $line"; fi
case "$1 $*" in
  *"-s gh:github.com"*) echo SECRET-gh ;;
  find*"-s Claude Code-credentials"*) [ -f '` + store + `' ] && cat '` + store + `' || exit 44 ;;
  add*) printf %s "${@: -1}" | python3 -c 'import sys; sys.stdout.write(bytes.fromhex(sys.stdin.read()).decode())' > '` + store + `' ;;
  *) exit 44 ;;
esac
`
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return prog, store
}

const signIn = `{"claudeAiOauth":{"accessToken":"old"},"mcpOAuth":{"x":"SECRET-mcp"}}`

func TestKeychainGivesOnlyTheClaudeSignIn(t *testing.T) {
	prog, store := fakeSecurity(t, signIn)
	k := &Keychain{AgentHome: t.TempDir(), Security: prog}
	ask := func(stdin string, args ...string) keychainAnswer {
		return k.answer(context.Background(), keychainRequest{Args: args, Stdin: stdin})
	}
	a := ask("", "find-generic-password", "-a", "op", "-w", "-s", claudeItem)
	if a.Code != 0 || !strings.Contains(a.Stdout, `"old"`) || strings.Contains(a.Stdout, "SECRET") {
		t.Fatalf("sign-in: %+v", a)
	}
	for _, args := range [][]string{
		{"find-generic-password", "-w", "-a", "op", "-s", "gh:github.com"},
		{"find-generic-password", "-w", "-a", "op"},
		{"find-generic-password", "-w", "-a", "op", "-s", claudeItem, "-s", "gh:github.com"},
		{"find-generic-password", "-w", "-a", `x" -s "gh:github.com`, "-s", claudeItem},
		{"find-generic-password", "-w", "-a", "-s", "-s", claudeItem},
		{"find-internet-password", "-w", "-a", "op", "-s", claudeItem},
		{"delete-generic-password", "-a", "op", "-s", claudeItem},
		{"add-generic-password", "-U", "-a", "op", "-s", claudeItem, "-X", hex.EncodeToString([]byte("garbage"))},
		{"add-generic-password", "-U", "-a", "op", "-s", "Claude Code", "-w", "key"},
		{"dump-keychain", "-d"},
		{},
	} {
		if a := ask("", args...); a.Code == 0 || strings.Contains(a.Stdout, "SECRET") {
			t.Errorf("%q: %+v", args, a)
		}
	}
	if a := ask("find-generic-password -w -a op -s gh:github.com\n", "-i"); a.Code == 0 {
		t.Errorf("through -i: %+v", a)
	}
	// A renewed sign-in, as Claude Code writes it. The user's MCP sign-ins stay.
	for _, long := range []string{"new", strings.Repeat("n", 5000)} {
		line := `add-generic-password -U -a "op" -s "Claude Code-credentials" -X "` + hex.EncodeToString([]byte(`{"claudeAiOauth":{"accessToken":"`+long+`"}}`)) + "\"\n"
		if a := ask(line, "-i"); a.Code != 0 {
			t.Fatalf("renew: %+v", a)
		}
		b, _ := os.ReadFile(store)
		if !strings.Contains(string(b), long) || !strings.Contains(string(b), "SECRET-mcp") {
			t.Fatalf("stored: %.200s", b)
		}
	}
	// The tokens and their times change, nothing else, and none gets lost.
	write(t, store, `{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","subscriptionType":"max"}}`)
	for value, want := range map[string]string{
		`{"claudeAiOauth":{"accessToken":"x"}}`:                                                     "",
		`{"claudeAiOauth":{"accessToken":"x","refreshToken":""}}`:                                   "",
		`{"claudeAiOauth":{"accessToken":"b","refreshToken":"s","subscriptionType":"x"},"url":"x"}`: `{"claudeAiOauth":{"accessToken":"b","refreshToken":"s","subscriptionType":"max"}}`,
	} {
		before, _ := os.ReadFile(store)
		a := ask("", "add-generic-password", "-U", "-a", "op", "-s", claudeItem, "-X", hex.EncodeToString([]byte(value)))
		if (a.Code == 0) != (want != "") {
			t.Errorf("%s: %+v", value, a)
		}
		if want == "" {
			want = string(before)
		}
		if got, _ := os.ReadFile(store); string(got) != want {
			t.Errorf("after %s the keychain holds %s", value, got)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(filepath.Dir(prog), "calls"))
	if strings.Contains(string(calls), hex.EncodeToString([]byte(`"new"`))) {
		t.Error("a short sign-in is in the arguments of a process")
	}
}

func TestKeychainFallsBackToTheFile(t *testing.T) {
	prog, _ := fakeSecurity(t, "")
	home := t.TempDir()
	k := &Keychain{AgentHome: home, Security: prog}
	line := `add-generic-password -U -a "op" -s "Claude Code-credentials" -X "` + hex.EncodeToString([]byte(`{"claudeAiOauth":{"accessToken":"new"}}`)) + `"`
	if a := k.answer(context.Background(), keychainRequest{Args: []string{"-i"}, Stdin: line}); a.Code == 0 {
		t.Fatal("a bot made a sign-in where there was none")
	}
	file := write(t, filepath.Join(home, ".claude", ".credentials.json"), signIn)
	if a := k.answer(context.Background(), keychainRequest{Args: []string{"-i"}, Stdin: line}); a.Code != 0 {
		t.Fatalf("renew: %+v", a)
	}
	if left, _ := os.ReadDir(filepath.Dir(file)); len(left) != 1 {
		t.Fatalf("left behind: %v", left)
	}
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), `"new"`) || !strings.Contains(string(b), "SECRET-mcp") {
		t.Fatalf("file: %s", b)
	}
}

func TestKeychainOverItsSocket(t *testing.T) {
	prog, _ := fakeSecurity(t, signIn)
	data, err := os.MkdirTemp("", "kc") // short: a socket's path may have 104 characters
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(data)
	k := &Keychain{AgentHome: t.TempDir(), Security: prog}
	if err := k.Serve(t.Context(), data, "/bin/acorn"); err != nil {
		t.Fatal(err)
	}
	if to, _ := os.Readlink(filepath.Join(HelpersDir(data), "security")); to != "/bin/acorn" {
		t.Fatalf("link: %q", to)
	}
	t.Setenv(KeychainEnv, KeychainSocket(data))
	var out, errs bytes.Buffer
	if code := Security([]string{"find-generic-password", "-a", "op", "-w", "-s", claudeItem}, nil, &out, &errs); code != 0 || !strings.Contains(out.String(), "old") {
		t.Fatalf("%d %s %s", code, &out, &errs)
	}
}
