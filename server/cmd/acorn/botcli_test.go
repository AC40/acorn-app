package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Codex runs its tool unless the hook ends with 2.
func TestHookStopsTheToolUnlessTheServerAllowsIt(t *testing.T) {
	const call = `{"tool_name": "Bash", "tool_input": {"command": "ls"}, "tool_use_id": "c1", "cwd": "/w"}`
	for _, c := range []struct {
		name, args, stdin, token string
		status                   int
		answer                   string
		want                     int
		says                     string
	}{
		{name: "allowed", args: "codex", stdin: call, token: "t", status: 200, answer: `{"allowed": true}`, want: 0},
		{name: "not allowed", args: "codex", stdin: call, token: "t", status: 200, answer: `{"allowed": false, "reason": "Not today."}`, want: 2, says: "Not today."},
		{name: "not allowed, no reason", args: "codex", stdin: call, token: "t", status: 200, answer: `{"allowed": false}`, want: 2, says: "did not allow"},
		{name: "the server fails", args: "codex", stdin: call, token: "t", status: 500, answer: `{"allowed": true}`, want: 2, says: "could not check"},
		{name: "the answer is broken", args: "codex", stdin: call, token: "t", status: 200, answer: `{"allowed": tr`, want: 2, says: "could not check"},
		{name: "no token", args: "codex", stdin: call, want: 2, says: "may not use tools"},
		{name: "no input", args: "codex", token: "t", want: 2, says: "could not read"},
		{name: "broken input", args: "codex", stdin: `{"tool_name": "Ba`, token: "t", want: 2, says: "could not read"},
		{name: "no tool", args: "codex", stdin: `{"cwd": "/w"}`, token: "t", want: 2, says: "could not read"},
		{name: "another agent", args: "other", stdin: call, token: "t", want: 2, says: "usage"},
		{name: "no agent", stdin: call, token: "t", want: 2, says: "usage"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got map[string]any
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&got)
				w.WriteHeader(c.status)
				io.WriteString(w, c.answer)
			}))
			defer s.Close()
			t.Setenv("ACORN_URL", s.URL)
			t.Setenv("ACORN_BOT_TOKEN", c.token)
			var stderr strings.Builder
			if code := cmdHook(strings.Fields(c.args), strings.NewReader(c.stdin), &stderr); code != c.want {
				t.Errorf("exit code %d, want %d", code, c.want)
			}
			if !strings.Contains(stderr.String(), c.says) {
				t.Errorf("says %q, want %q", stderr.String(), c.says)
			}
			if (got != nil) != (c.status != 0) {
				t.Errorf("the server was asked: %v", got)
			}
			if got != nil && (got["tool"] != "Bash" || got["id"] != "c1" || got["cwd"] != "/w" || got["input"].(map[string]any)["command"] != "ls") {
				t.Errorf("the server got %v", got)
			}
		})
	}
}
