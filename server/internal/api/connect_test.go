package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/api"
)

func TestPublicInfoAndPairingLink(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var mine, open map[string]any
	h.do("GET", "/api/info", nil, 200, &mine)
	token := h.token
	h.token = ""
	h.do("GET", "/api/info", nil, 200, &open)
	if mine["dataDir"] == "" || mine["hostname"] == "" {
		t.Errorf("a paired device does not see the host: %v", mine)
	}
	for _, k := range []string{"hostname", "dataDir", "os", "arch"} {
		if open[k] != "" {
			t.Errorf("a stranger sees %s = %v", k, open[k])
		}
	}

	code, err := api.NewPairingLink(context.Background(), h.app.Store, "chat", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if link := api.ConnectLink("https://a.example/", code); link != "https://a.example/connect#"+code || len(code) != 32 {
		t.Fatal(link)
	}
	for range 10 {
		h.do("POST", "/api/pair", map[string]any{"code": "000000", "deviceName": "x", "platform": "cli"}, 400, nil)
	}
	h.do("POST", "/api/pair", map[string]any{"code": "000000", "deviceName": "x", "platform": "cli"}, 429, nil)
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "x", "platform": "cli"}, 200, nil)
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "x", "platform": "cli"}, 400, nil)
	h.token = token
	resp, err := http.Get(h.srv.URL + "/connect")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if page, _ := io.ReadAll(resp.Body); !strings.Contains(string(page), "acorn://pair?url=") {
		t.Errorf("the connect page does not open the app (%d)", resp.StatusCode)
	}
}

type signalBody struct {
	io.ReadCloser
	once  sync.Once
	asked chan<- struct{}
}

func (b *signalBody) Read(p []byte) (int, error) {
	b.once.Do(func() { b.asked <- struct{}{} })
	return b.ReadCloser.Read(p)
}

func TestPairingLimitHoldsForParallelGuesses(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	const n, fitsTheQueueOfAMac = 300, 50
	asked := make(chan struct{}, n)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = &signalBody{ReadCloser: r.Body, asked: asked}
		h.app.API.Handler().ServeHTTP(w, r)
	}))
	defer srv.Close()
	statuses, failed := make(chan int, n), make(chan error, n)
	var bodies []*io.PipeWriter
	defer func() {
		for _, pw := range bodies {
			_ = pw.Close()
		}
	}()
	for i := range n {
		pr, pw := io.Pipe()
		bodies = append(bodies, pw)
		go func() {
			resp, err := http.Post(srv.URL+"/api/pair", "application/json", pr)
			if err != nil {
				failed <- err
				statuses <- 0
				return
			}
			resp.Body.Close()
			statuses <- resp.StatusCode
		}()
		if (i+1)%fitsTheQueueOfAMac != 0 {
			continue
		}
		for range fitsTheQueueOfAMac {
			select {
			case <-asked:
			case err := <-failed:
				t.Fatal(err)
			case status := <-statuses:
				t.Fatalf("a request ended with %d before its code was sent", status)
			}
		}
	}
	for _, pw := range bodies {
		go func() {
			_, _ = pw.Write([]byte(`{"code":"no-code","deviceName":"x","platform":"cli"}`))
			_ = pw.Close()
		}()
	}
	got := map[int]int{}
	for range n {
		got[<-statuses]++
	}
	if got[400] != 10 || got[429] != n-10 {
		t.Errorf("answers by status: %v; want 10 codes looked up, the others refused", got)
	}
}
