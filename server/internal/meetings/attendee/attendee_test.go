package attendee

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type picky struct {
	bytes.Buffer
	most int64
}

func (p *picky) Expect(n int64) error {
	if n > p.most {
		return errors.New("no room")
	}
	return nil
}

func TestDownload(t *testing.T) {
	stalled = 200 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("sound"))
		case "/slow": // slower than the limit in all, but it never stops
			for range 6 {
				_, _ = w.Write([]byte("x"))
				w.(http.Flusher).Flush()
				time.Sleep(60 * time.Millisecond)
			}
		case "/stuck":
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.WriteHeader(403)
			_, _ = w.Write([]byte("<Error><Code>AccessDenied</Code><SignatureProvided>SECRET</SignatureProvided></Error>"))
		}
	}))
	defer srv.Close()
	get := func(path string, most int64) (string, error) {
		w := &picky{most: most}
		_, _, err := (&Client{}).Download(context.Background(), File{URL: srv.URL + path + "?sig=SECRET"}, w)
		if err != nil && strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the link is in the error: %v", path, err)
		}
		return w.String(), err
	}
	if got, err := get("/ok", 100); got != "sound" || err != nil {
		t.Fatal(got, err)
	}
	if got, err := get("/ok", 3); got != "" || err == nil {
		t.Fatal(got, err)
	}
	if got, err := get("/slow", 100); got != "xxxxxx" || err != nil {
		t.Fatal(got, err)
	}
	if _, err := get("/stuck", 100); err == nil || !strings.Contains(err.Error(), "stopped coming") {
		t.Fatal(err)
	}
	if _, err := get("/no", 100); StatusOf(err) != 403 || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatal(err)
	}
	srv.Close()
	if _, err := get("/ok", 100); err == nil {
		t.Fatal("no error")
	}
}
