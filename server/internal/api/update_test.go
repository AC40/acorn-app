package api_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/release"
	"acorn/internal/selfupdate"
)

func TestUpdateOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/SHA256SUMS" {
			_, _ = fmt.Fprintf(w, "%x  VERSION\n", sha256.Sum256([]byte("0.9.0\n")))
			return
		}
		_, _ = w.Write([]byte("0.9.0\n"))
	}))
	defer rel.Close()
	launched := 0
	h.app.API.Updates = selfupdate.New(selfupdate.Options{Store: h.app.Store, DataDir: t.TempDir(), Version: "0.3.0", Source: release.From(rel.URL, release.AnyRelease),
		Way:    func() selfupdate.Way { return selfupdate.Way{Can: true} },
		Busy:   func(context.Context) ([]string, error) { return []string{"Pip"}, nil },
		Tell:   func(context.Context, string, string) {},
		Launch: func(selfupdate.Way, string) error { launched++; return nil }})
	var st selfupdate.Status
	h.do("POST", "/api/update/check", nil, 200, &st)
	if !st.Newer || st.Latest != "0.9.0" || len(st.Busy) != 1 || st.State != "idle" {
		t.Fatalf("%+v", st)
	}
	h.do("POST", "/api/update", map[string]any{"whenIdle": true}, 202, &st)
	if st.State != "waiting" || launched != 0 {
		t.Fatalf("%+v", st)
	}
	h.do("DELETE", "/api/update", nil, 200, &st)
	if st.State != "idle" {
		t.Fatalf("%+v", st)
	}
	h.do("POST", "/api/update", map[string]any{}, 202, &st)
	if st.State != "running" || launched != 1 {
		t.Fatalf("%+v", st)
	}
	h.do("POST", "/api/update", map[string]any{}, 409, nil)
	h.do("PUT", "/api/update", map[string]any{}, 400, nil)
	h.do("PUT", "/api/update", map[string]any{"nightlies": true}, 409, nil) // releases from another place
	h.do("PUT", "/api/update", map[string]any{"nightlies": false}, 200, nil)

	// Every device hears about the choice, also one that may not make it.
	source := release.From(rel.URL, release.AnyRelease)
	source.Nightly = rel.URL + "/nightly"
	h.app.API.Updates = selfupdate.New(selfupdate.Options{Store: h.app.Store, DataDir: t.TempDir(), Version: "0.3.0", Source: source,
		Way:    func() selfupdate.Way { return selfupdate.Way{CanNightlies: true} },
		Busy:   func(context.Context) ([]string, error) { return nil, nil },
		Tell:   func(context.Context, string, string) {},
		Launch: func(selfupdate.Way, string) error { return nil }})
	h.do("PUT", "/api/update", map[string]any{"nightlies": true}, 200, &st)
	var info domain.ServerInfo
	h.do("GET", "/api/info", nil, 200, &info)
	if !st.Nightlies || !st.CanNightlies || !info.Nightlies {
		t.Fatalf("%+v %+v", st, info)
	}
}
