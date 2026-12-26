package usage

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goodList = `{
 "anthropic":{"models":{
  "claude-opus-9":{"cost":{"input":6,"output":30,"cache_read":0.6,"cache_write":7.5},"limit":{"context":2000000}},
  "claude-opus-5-6":{"cost":{"input":3,"output":15,"cache_read":0.15,"cache_write":3.75},"limit":{"context":1000000}}}},
 "openai":{"models":{
  "gpt-9":{"cost":{"input":2,"output":10,"cache_read":0.2,"tiers":[{"input":4,"output":15,"cache_read":0.4,"tier":{"type":"context","size":272000}}]},"limit":{"context":1050000}},
  "gpt-6-luna":{"cost":{"input":100,"output":0.5},"limit":{"context":1050000}},
  "gpt-free":{"cost":{"input":0,"output":0},"limit":{"context":12}},
  "gpt-minus":{"cost":{"input":-2,"output":10}},
  "gpt-odd":{"cost":{"input":1,"output":5,"cache_read":50,"cache_write":99,"tiers":[{"input":0.01,"output":5,"tier":{"type":"context","size":200000}}]}}}},
 "google":{"models":{"gemini-9":{"cost":{"input":1,"output":5},"limit":{"context":1048576}}}},
 "someone":{"models":{"claude-opus-9":{"cost":{"input":1,"output":1}}}}}`

// newPriceList returns prices with a list on a server of the test: *body is the
// list, "" when the server is down. asked has the ETag of each request.
func newPriceList(t *testing.T, body *string, on *bool) (d PriceDeps, asked *[]string) {
	t.Helper()
	asked = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Header.Get("If-None-Match"))
		if *body == "" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("If-None-Match") == `"1"` {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", `"1"`)
		w.Write([]byte(*body))
	}))
	t.Cleanup(srv.Close)
	return PriceDeps{URL: srv.URL, File: filepath.Join(t.TempDir(), "prices.json"), Client: srv.Client(), Log: slog.New(slog.DiscardHandler),
		On: func(context.Context) bool { return *on }}, asked
}

func TestPriceListRefresh(t *testing.T) {
	body, on := goodList, true
	d, asked := newPriceList(t, &body, &on)
	l := NewPrices(d)
	if err := l.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, ok := l.of("claude-opus-9-20270101"); !ok || p.Input != 6 || l.WindowOf("claude-opus-9") != 2000000 {
		t.Errorf("new model %+v %v", p, ok)
	}
	if p, _ := l.of("claude-opus-5-6"); p.Input != 3 {
		t.Errorf("changed price %+v", p)
	}
	if c, _ := l.EstimateCall("gpt-9", 300_000, 0, 0, 0); !near(c, 1.2) {
		t.Errorf("long prompt %v", c)
	}
	if p, _ := l.of("claude-opus-4-1"); p.Input != 15 {
		t.Errorf("a model the list does not have: %+v", p)
	}
	// What cannot be right is not taken.
	if p, _ := l.of("gpt-6-luna"); p.Input != 0.10 {
		t.Errorf("a thousandfold price %+v", p)
	}
	for _, m := range []string{"gpt-free", "gpt-minus"} {
		if p, ok := l.of(m); ok {
			t.Errorf("%s: %+v", m, p)
		}
	}
	if l.WindowOf("gpt-free") != 0 {
		t.Error("a window of 12 tokens")
	}
	if p, _ := l.of("gpt-odd"); p.CacheRead != 0 || p.CacheWrite != 0 || p.Long != nil {
		t.Errorf("odd parts %+v", p)
	}
	if l.AsOf() != time.Now().UTC().Format(time.DateOnly) {
		t.Error(l.AsOf())
	}

	// Not again on the same day, and with the tag on the next one.
	if err := l.refresh(context.Background()); err != nil || len(*asked) != 1 {
		t.Errorf("%v %v", err, *asked)
	}
	l.copy.Asked = time.Now().Add(-25 * time.Hour)
	if err := l.refresh(context.Background()); err != nil || len(*asked) != 2 || (*asked)[1] != `"1"` {
		t.Errorf("%v %v", err, *asked)
	}
	if p, _ := l.of("claude-opus-9"); p.Input != 6 {
		t.Error("a 304 lost the prices")
	}

	// The copy is there after a start without the internet.
	again := NewPrices(d)
	if p, _ := again.of("claude-opus-9"); p.Input != 6 || again.WindowOf("gpt-9") != 1050000 {
		t.Errorf("from the file: %+v", p)
	}
}

func TestPriceListKeepsTheLastGoodCopy(t *testing.T) {
	body, on := goodList, true
	d, asked := newPriceList(t, &body, &on)
	l := NewPrices(d)
	if err := l.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "<html>", "{}", strings.ReplaceAll(goodList, `"input"`, `"in"`)} {
		body = bad
		l.copy.Asked, l.copy.ETag = time.Time{}, ""
		if err := l.refresh(context.Background()); err == nil {
			t.Errorf("%.20q was taken", bad)
		}
		if p, _ := l.of("claude-opus-9"); p.Input != 6 {
			t.Errorf("%.20q lost the prices", bad)
		}
		// A failure is a try too: the next one is tomorrow.
		n := len(*asked)
		if l.refresh(context.Background()); len(*asked) != n {
			t.Errorf("%.20q: asked again at once", bad)
		}
	}
	if err := os.WriteFile(d.File, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, _ := NewPrices(d).of("claude-opus-5-6"); p.Input != 4 {
		t.Errorf("a broken file: %+v", p)
	}
}

func TestPriceListTurnedOff(t *testing.T) {
	body, on := goodList, false
	d, asked := newPriceList(t, &body, &on)
	l := NewPrices(d)
	if err := l.refresh(context.Background()); err != nil || len(*asked) != 0 {
		t.Errorf("%v %v", err, *asked)
	}
	if _, ok := l.of("claude-opus-9"); ok || l.AsOf() != builtInAsOf {
		t.Error("prices from nowhere")
	}
}

// A new version of Acorn brings newer prices than an old copy.
func TestNewerTableWins(t *testing.T) {
	body, on := goodList, false
	d, _ := newPriceList(t, &body, &on)
	b, _ := json.Marshal(priceCopy{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Models: map[string]listModel{
		"claude-opus-5-6": {Price: &Price{Input: 3, Output: 15}, Window: 900_000}, "claude-opus-9": {Price: &Price{Input: 6, Output: 30}}}})
	if err := os.WriteFile(d.File, b, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewPrices(d)
	p, _ := l.of("claude-opus-5-6")
	q, _ := l.of("claude-opus-9")
	if p.Input != 4 || q.Input != 6 || l.AsOf() != builtInAsOf {
		t.Errorf("%+v %+v %s", p, q, l.AsOf())
	}
}

func TestCheapBelow(t *testing.T) {
	l := builtIn(t)
	if n := l.CheapBelow("gpt-6-sol"); n != 272_000 {
		t.Errorf("gpt-6-sol: %d", n)
	}
	if n := l.CheapBelow("gpt-4o"); n != 0 {
		t.Errorf("gpt-4o: %d", n)
	}
}
