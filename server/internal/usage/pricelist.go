package usage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"acorn/internal/deps"
)

// PriceListURL is a public list of models with their prices and context
// windows (MIT license, kept by the community at github.com/anomalyco/models.dev;
// its numbers are the list prices of the providers).
const PriceListURL = "https://models.dev/api.json"

// table is the prices and context windows of one moment.
type table struct {
	prices  map[string]Price
	windows map[string]int
	asOf    string // day of the prices
}

// PriceDeps are what Prices works with. Log has a default.
type PriceDeps struct {
	URL    string // the list, PriceListURL
	File   string // the last good copy
	Client *http.Client
	// On says whether the user lets Acorn ask.
	On  func(ctx context.Context) bool
	Log *slog.Logger
}

// Prices knows what models cost and how long their context is. It keeps both
// up to date without a new version of Acorn: Run reads the public list at most
// once a day and keeps the last good copy in a file. The table in prices.go is
// there without it.
type Prices struct {
	d     PriceDeps
	table atomic.Pointer[table]
	copy  priceCopy // only New and then Run touch it
}

// NewPrices takes the prices of the file. Run keeps them up to date.
func NewPrices(d PriceDeps) *Prices {
	deps.Check("prices", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	l := &Prices{d: d}
	l.table.Store(&table{prices: prices, asOf: builtInAsOf})
	b, err := os.ReadFile(d.File)
	if errors.Is(err, fs.ErrNotExist) {
		return l
	}
	var c priceCopy
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		d.Log.Warn("usage: the saved price list cannot be read", "err", err)
		return l
	}
	l.use(c)
	return l
}

// AsOf is the day of the prices that are in use.
func (l *Prices) AsOf() string { return l.table.Load().asOf }

// WindowOf is the context window of a model by the list, 0 = not known.
func (l *Prices) WindowOf(model string) int {
	w, _ := find(l.table.Load().windows, model)
	return w
}

// CheapBelow is the length of a prompt above which a model costs more, 0 = the
// price is the same for all.
func (l *Prices) CheapBelow(model string) int {
	if p, ok := l.of(model); ok && p.Long != nil {
		return int(p.LongAbove)
	}
	return 0
}

// priceCopy is the file.
type priceCopy struct {
	// Asked is the last time the list was asked for, also without success.
	Asked time.Time `json:"asked"`
	// At is when the list was last found to be as it is here.
	At     time.Time            `json:"at"`
	ETag   string               `json:"etag,omitempty"`
	Models map[string]listModel `json:"models"`
}

type listModel struct {
	Price  *Price `json:"price,omitempty"`
	Window int    `json:"window,omitempty"`
}

const priceListEvery = 24 * time.Hour

// use makes a copy the current one. Models the list does not have keep the
// price of the built-in table, and a table that is newer than the copy (a new
// version of Acorn) wins.
func (l *Prices) use(c priceCopy) {
	l.copy = c
	if len(c.Models) == 0 {
		return
	}
	t := &table{prices: maps.Clone(prices), windows: map[string]int{}, asOf: c.At.UTC().Format(time.DateOnly)}
	older := t.asOf < builtInAsOf
	for id, m := range c.Models {
		id = modelKey(id)
		if m.Window > 0 {
			t.windows[id] = m.Window
		}
		if _, known := t.prices[id]; m.Price != nil && !(known && older) {
			t.prices[id] = *m.Price
		}
	}
	if older {
		t.asOf = builtInAsOf
	}
	l.table.Store(t)
}

// Run asks for the list when it is time, until ctx ends.
func (l *Prices) Run(ctx context.Context) {
	t := time.NewTimer(time.Minute) // the start of the server has better things to do
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := l.refresh(ctx); err != nil {
			l.d.Log.Info("usage: the price list could not be refreshed", "err", err)
		}
		t.Reset(time.Hour)
	}
}

// refresh asks for the list when the last time was a day ago or more, and the
// user has not turned it off.
func (l *Prices) refresh(ctx context.Context) error {
	if time.Since(l.copy.Asked) < priceListEvery || !l.d.On(ctx) {
		return nil
	}
	c := l.copy
	c.Asked = time.Now().UTC()
	models, etag, err := l.fetch(ctx, c.ETag)
	if err == nil {
		c.At = c.Asked
		if models != nil { // else it has not changed
			c.Models, c.ETag = models, etag
		}
		l.use(c)
	}
	l.copy = c
	return cmp.Or(err, l.save(c))
}

func (l *Prices) save(c priceCopy) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp := l.d.File + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, l.d.File)
}

// apiModel is a model in the public list.
type apiModel struct {
	Cost *struct {
		apiPrice
		Tiers []struct {
			apiPrice
			Tier struct {
				Type string `json:"type"`
				Size int64  `json:"size"`
			} `json:"tier"`
		} `json:"tiers"`
	} `json:"cost"`
	Limit struct {
		Context int `json:"context"`
	} `json:"limit"`
}

type apiPrice struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
}

type apiProvider struct {
	Models map[string]apiModel `json:"models"`
}

// fetch reads the list. models is nil when it has not changed since etag.
func (l *Prices) fetch(ctx context.Context, etag string) (models map[string]listModel, newTag string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", l.d.URL, nil)
	if err != nil {
		return nil, "", err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := l.d.Client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && etag != "" {
		return nil, etag, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("the price list answered %s", resp.Status)
	}
	// Only the providers whose own API Acorn talks to; OpenRouter says itself
	// what a call cost.
	var list struct {
		Anthropic, OpenAI, Google apiProvider
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&list); err != nil {
		return nil, "", fmt.Errorf("the price list cannot be read: %w", err)
	}
	models = map[string]listModel{}
	for _, p := range []apiProvider{list.Anthropic, list.OpenAI, list.Google} {
		good := 0
		for id, m := range p.Models {
			lm := listModel{Price: sanePrice(id, m), Window: m.Limit.Context}
			if lm.Window < 4_000 || lm.Window > 20_000_000 {
				lm.Window = 0
			}
			if lm.Price != nil {
				good++
			}
			if lm != (listModel{}) {
				models[id] = lm
			}
		}
		if good == 0 {
			return nil, "", fmt.Errorf("the price list has changed its form")
		}
	}
	return models, resp.Header.Get("ETag"), nil
}

// sanePrice is the price of a listed model, nil when it cannot be right: the
// numbers come from other people, and spending limits count with them.
func sanePrice(id string, m apiModel) *Price {
	if m.Cost == nil {
		return nil
	}
	p, ok := m.Cost.price()
	if !ok {
		return nil
	}
	// Prices change, but not tenfold.
	if known, there := prices[modelKey(id)]; there && (off(p.Input, known.Input) || off(p.Output, known.Output)) {
		return nil
	}
	for _, t := range m.Cost.Tiers {
		long, ok := t.price()
		if t.Tier.Type == "context" && t.Tier.Size > 0 && ok && long.Input >= p.Input && !off(long.Input, p.Input) && (p.Long == nil || t.Tier.Size < p.LongAbove) {
			p.Long, p.LongAbove = &long, t.Tier.Size
		}
	}
	return &p
}

func (a apiPrice) price() (Price, bool) {
	const most = 1000 // dollars for a million tokens
	if !(a.Input > 0 && a.Input <= most && a.Output > 0 && a.Output <= 5*most) {
		return Price{}, false
	}
	p := Price{Input: a.Input, Output: a.Output, CacheRead: a.CacheRead, CacheWrite: a.CacheWrite}
	if p.CacheRead < 0 || p.CacheRead > p.Input {
		p.CacheRead = 0
	}
	if p.CacheWrite < 0 || p.CacheWrite > 4*p.Input {
		p.CacheWrite = 0
	}
	return p, true
}

func off(a, b float64) bool { return a > 10*b || b > 10*a }
