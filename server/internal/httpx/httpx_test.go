package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(ctx context.Context, body string, h HandlerFunc) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/api/x", strings.NewReader(body)))
	return w
}

func TestTheErrorBody(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		body   string
	}{
		{Invalid("The name is empty.", ""), 400, `{"error":{"code":"invalid_input","message":"The name is empty.","hint":""}}`},
		{fmt.Errorf("save it: %w", Err(409, "taken", "It is there.", "Take another.")), 409, `{"error":{"code":"taken","message":"It is there.","hint":"Take another."}}`},
		{&Error{Status: 409, Code: "wrong_offset", Message: "No.", Details: map[string]any{"received": 3}}, 409,
			`{"error":{"code":"wrong_offset","message":"No.","hint":"","details":{"received":3}}}`},
	} {
		w := serve(t.Context(), "", func(http.ResponseWriter, *http.Request) error { return c.err })
		if got := strings.TrimSpace(w.Body.String()); w.Code != c.status || got != c.body || w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("%v: %d %s", c.err, w.Code, got)
		}
	}
}

func TestAFaultIsForTheLogAndNotForTheApp(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	broken := func(http.ResponseWriter, *http.Request) error { return errors.New("open /home/ada/secret.db") }

	w := serve(t.Context(), "", broken)
	if w.Code != 500 || strings.Contains(w.Body.String(), "secret.db") || !strings.Contains(w.Body.String(), `"code":"internal"`) {
		t.Errorf("the app: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(log.String(), "level=ERROR") || !strings.Contains(log.String(), "secret.db") {
		t.Errorf("the log: %s", &log)
	}

	log.Reset()
	gone, hangUp := context.WithCancel(t.Context())
	hangUp()
	if serve(gone, "", broken); !strings.Contains(log.String(), "level=INFO") || !strings.Contains(log.String(), "secret.db") {
		t.Errorf("the log for an app that hung up: %s", &log)
	}
}

func TestTheLogNamesTheRouteAndNeverTheURL(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	mux := http.NewServeMux()
	mux.Handle("GET /api/threads/{id}", HandlerFunc(func(http.ResponseWriter, *http.Request) error { return errors.New("broken") }))
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/threads/thread-7?q=surprise+party", nil))
	if s := log.String(); !strings.Contains(s, "/api/threads/{id}") || strings.Contains(s, "thread-7") || strings.Contains(s, "surprise") {
		t.Errorf("the log: %s", s)
	}
}

func TestABadBodyIsToldWithoutGoWords(t *testing.T) {
	for body, want := range map[string]string{
		`{"name":3}`: `The request is not valid: "name" has the wrong type.`,
		`{"name":`:   "The request is not valid JSON.",
		`"Ada"`:      "The request is not valid: a value has the wrong type.",
	} {
		w := serve(t.Context(), body, func(w http.ResponseWriter, r *http.Request) error {
			var in struct {
				Name string `json:"name"`
			}
			return Decode(r, &in)
		})
		var got struct{ Error Error }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Error.Message != want {
			t.Errorf("%s: %q (%v), want %q", body, got.Error.Message, err, want)
		}
	}
}

func TestDecode(t *testing.T) {
	large := `{"name":"` + strings.Repeat("x", maxBody) + `"}`
	for _, c := range []struct {
		name, body       string
		status, optional int
	}{
		{"good", `{"name":"Ada"}`, 204, 204},
		{"none", ``, 400, 204},
		{"blank", " \n", 400, 204},
		{"cut off", `{"name":`, 400, 400},
		{"wrong type", `{"name":3}`, 400, 400},
		{"too large", large, 413, 413},
	} {
		for want, decode := range map[*int]func(*http.Request, any) error{&c.status: Decode, &c.optional: DecodeOptional} {
			w := serve(t.Context(), c.body, func(w http.ResponseWriter, r *http.Request) error {
				var in struct{ Name string }
				if err := decode(r, &in); err != nil {
					return err
				}
				Write(w, 204, nil)
				return nil
			})
			if w.Code != *want {
				t.Errorf("%s: %d, want %d: %s", c.name, w.Code, *want, w.Body)
			}
		}
	}
}
