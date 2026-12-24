package secretrun

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	secrets := map[string]string{"DEMO_PASSWORD": "made-up-password-value", "API_KEY": "made-up-api-value"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/internal/secrets/resolve", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bot-token" {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "unauthorized", "message": "Bot token is not valid.", "hint": "Restart the bot."}})
			return
		}
		var req struct{ Names []string }
		json.NewDecoder(r.Body).Decode(&req)
		vals := map[string]string{}
		for _, n := range req.Names {
			v, ok := secrets[n]
			if !ok {
				w.WriteHeader(403)
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "secret_not_allowed", "message": "This bot may not use " + n + ".", "hint": "Ask the user to share it with the bot."}})
				return
			}
			vals[n] = v
		}
		json.NewEncoder(w).Encode(map[string]any{"values": vals})
	})
	mux.HandleFunc("GET /api/internal/secrets", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"secrets":[{"name":"DEMO_PASSWORD","label":"Demo"},{"name":"API_KEY"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestRunScrubsOutputAndKeepsExitCode(t *testing.T) {
	srv := fakeServer(t)
	var out, errb bytes.Buffer
	script := `echo "pw=$PW"; printf '%s' "$PW" | base64; echo "key=$KEY" >&2; printf 'split: %s' "$PW" | fold -w 3; echo; exit 3`
	code, err := Run(context.Background(), Options{
		ServerURL: srv.URL, BotToken: "bot-token",
		Env:   map[string]string{"PW": "DEMO_PASSWORD", "KEY": "API_KEY"},
		Argv:  []string{"sh", "-c", script},
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 {
		t.Fatalf("exit code %d", code)
	}
	all := out.String() + errb.String()
	for _, leak := range []string{"made-up-password-value", base64.StdEncoding.EncodeToString([]byte("made-up-password-value")), "made-up-api-value"} {
		if strings.Contains(all, leak) {
			t.Fatalf("leaked %q in %q", leak, all)
		}
	}
	if !strings.Contains(out.String(), "pw=[secret:DEMO_PASSWORD]") || !strings.Contains(errb.String(), "key=[secret:API_KEY]") {
		t.Fatalf("out %q err %q", out.String(), errb.String())
	}
	t.Logf("stdout: %q", out.String())
}

func TestRunErrors(t *testing.T) {
	srv := fakeServer(t)
	_, err := Run(context.Background(), Options{ServerURL: srv.URL, BotToken: "bot-token",
		Env: map[string]string{"X": "OTHER"}, Argv: []string{"true"}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	ae, ok := err.(*APIError)
	if !ok || ae.Code != "secret_not_allowed" || ae.Hint == "" {
		t.Fatalf("want API error, got %#v", err)
	}
	_, err = Run(context.Background(), Options{ServerURL: srv.URL, BotToken: "nope",
		Env: map[string]string{"X": "API_KEY"}, Argv: []string{"true"}})
	if ae, ok := err.(*APIError); !ok || ae.Status != 401 {
		t.Fatalf("want 401, got %v", err)
	}
	code, err := Run(context.Background(), Options{ServerURL: srv.URL, BotToken: "bot-token", Argv: []string{"definitely-not-a-command-xyz"}})
	if code != 127 || err == nil {
		t.Fatalf("not found: %d %v", code, err)
	}
	code, _ = Run(context.Background(), Options{Argv: []string{"sh", "-c", "kill -TERM $$"}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	if code != 128+15 {
		t.Fatalf("signal exit code %d", code)
	}
}

func TestListAndParse(t *testing.T) {
	srv := fakeServer(t)
	list, err := ListSecrets(context.Background(), srv.URL, "bot-token")
	if err != nil || len(list) != 2 || list[0].Name != "DEMO_PASSWORD" || list[0].Label != "Demo" {
		t.Fatalf("list %v %v", list, err)
	}
	m, err := ParseEnvFlags([]string{"GH=GITHUB_TOKEN", "API_KEY"})
	if err != nil || m["GH"] != "GITHUB_TOKEN" || m["API_KEY"] != "API_KEY" {
		t.Fatalf("parse %v %v", m, err)
	}
	if _, err := ParseEnvFlags([]string{"=X"}); err == nil {
		t.Fatal("bad flag accepted")
	}
}
