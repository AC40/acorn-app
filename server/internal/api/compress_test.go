package api

import (
	"acorn/internal/httpx"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func compressServer(t *testing.T, h http.HandlerFunc) (get func(path string, header ...string) *http.Response) {
	t.Helper()
	s := &Server{}
	srv := httptest.NewServer(s.recoverer(compress(h)))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	return func(path string, header ...string) *http.Response {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
}

func unpacked(t *testing.T, resp *http.Response) string {
	t.Helper()
	z, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCompressPacksLongJSON(t *testing.T) {
	long := map[string]string{"text": strings.Repeat("hello acorn ", 500)}
	get := compressServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/short" {
			httpx.Write(w, 201, map[string]int{"n": 1})
			return
		}
		httpx.Write(w, 200, long)
	})
	resp := get("/api/bots")
	if resp.Header.Get("Content-Encoding") != "gzip" || resp.Header.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("not packed: %v", resp.Header)
	}
	if got := unpacked(t, resp); !strings.Contains(got, long["text"]) {
		t.Fatalf("the answer changed: %.80s", got)
	}
	for _, c := range []struct{ path, name, value string }{
		{"/api/bots", "Accept-Encoding", "identity"},
		{"/api/bots", "Accept-Encoding", "br, gzip;q=0"},
		{"/api/bots", "Range", "bytes=0-10"},
		{"/api/internal/secrets", "X-None", ""},
		{"/mcp/bots/1", "X-None", ""},
	} {
		if e := get(c.path, c.name, c.value).Header.Get("Content-Encoding"); e != "" {
			t.Errorf("%s with %s: %s was packed", c.path, c.name, c.value)
		}
	}
	short := get("/api/short")
	b, _ := io.ReadAll(short.Body)
	if short.StatusCode != 201 || short.Header.Get("Content-Encoding") != "" || string(b) != "{\"n\":1}\n" {
		t.Errorf("a short answer: %d %v %q", short.StatusCode, short.Header, b)
	}
}

func TestCompressLeavesPicturesAndEvents(t *testing.T) {
	body := bytes.Repeat([]byte("abcdefgh"), 1000)
	get := compressServer(t, func(w http.ResponseWriter, r *http.Request) {
		if k := r.URL.Query().Get("kind"); k != "" {
			w.Header().Set("Content-Type", k)
		}
		http.ServeContent(w, r, "", time.Unix(1, 0), bytes.NewReader(body))
	})
	for _, kind := range []string{"image/png", "text/event-stream", "application/zip", "audio/ogg"} {
		resp := get("/api/files/content?kind=" + kind)
		b, _ := io.ReadAll(resp.Body)
		if resp.Header.Get("Content-Encoding") != "" || resp.ContentLength != int64(len(body)) || !bytes.Equal(b, body) {
			t.Errorf("%s: %v, %d bytes", kind, resp.Header, len(b))
		}
	}
	// A text file: packed, and no longer offered in parts.
	resp := get("/api/files/content?kind=text/markdown")
	if resp.Header.Get("Accept-Ranges") != "" || unpacked(t, resp) != string(body) {
		t.Errorf("text: %v", resp.Header)
	}
	part := get("/api/files/content?kind=text/markdown", "Range", "bytes=8-15")
	if b, _ := io.ReadAll(part.Body); part.StatusCode != 206 || string(b) != "abcdefgh" {
		t.Errorf("a part: %d %q", part.StatusCode, b)
	}
}

func TestCompressFlush(t *testing.T) {
	more := make(chan bool)
	get := compressServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		first := "first\n"
		if r.URL.Path == "/api/long" {
			first = strings.Repeat("first\n", 1000)
		}
		_, _ = io.WriteString(w, first)
		w.(http.Flusher).Flush()
		<-more
		_, _ = io.WriteString(w, "second\n")
	})
	read := func(r io.Reader) string {
		b := make([]byte, 6)
		done := make(chan error, 1)
		go func() { _, err := io.ReadFull(r, b); done <- err }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("nothing came before the end of the answer")
		}
		return string(b)
	}
	short := get("/api/short")
	if got := read(short.Body); got != "first\n" {
		t.Fatalf("got %q", got)
	}
	more <- true
	long := get("/api/long")
	z, err := gzip.NewReader(long.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(z); got != "first\n" {
		t.Fatalf("got %q", got)
	}
	more <- true
	rest, err := io.ReadAll(z)
	if err != nil || !strings.HasSuffix(string(rest), "first\nsecond\n") {
		t.Fatalf("the rest: %v, %d bytes", err, len(rest))
	}
}

func TestCompressBrokenAnswerHasNoEnd(t *testing.T) {
	get := compressServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, strings.Repeat("half\n", 1000))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	z, err := gzip.NewReader(get("/api/x").Body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(z); err == nil {
		t.Fatal("half an answer looks whole")
	}
}
