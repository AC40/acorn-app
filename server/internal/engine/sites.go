package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/sites"
	"acorn/internal/store"
)

// A bot whose internet is a list of websites, and what happens when it wants
// another one: the user gets a card, and a yes puts the website on the list.
//
// The card belongs to the engine and not to who asked: a tool of the agent waits
// for the answer and can give up long before it comes, and a command does not
// wait at all. What an answer means is done where it arrives (runSiteAsk), so it
// is done once, whoever still waits. When nobody does, the bot hears of it.

// SiteGate knows which websites a bot may open (sites.Service).
type SiteGate interface {
	Check(ctx context.Context, botID, host string) error
	Client(botID string, base *http.Client) *http.Client
	Note(bot domain.Bot) string
	// Allow puts a website on the list of a bot. A bot without a list needs
	// none.
	Allow(ctx context.Context, botID, host string) error
}

const (
	// siteQuiet is how long a website the user refused is not asked for again.
	siteQuiet = 24 * time.Hour
	// maxSiteCards of one bot wait at the same time.
	maxSiteCards = 5
	// codeSiteBlocked marks a line in the thread about a website.
	codeSiteBlocked = "site_blocked"
)

// siteKey is a website that one bot wants.
type siteKey struct{ botID, host string }

type siteAsks struct {
	mu      sync.Mutex
	open    map[siteKey]*siteAsk
	refused dayMarks // the user said no
	told    dayMarks // the thread has a line about it
}

// dayMarks are things that count for siteQuiet after they happened.
type dayMarks map[siteKey]time.Time

func (m dayMarks) has(k siteKey, now time.Time) bool { return now.Before(m[k].Add(siteQuiet)) }

func (m dayMarks) set(k siteKey, now time.Time) {
	maps.DeleteFunc(m, func(old siteKey, _ time.Time) bool { return !m.has(old, now) })
	m[k] = now
}

// siteAsk is a card that waits.
type siteAsk struct {
	waiting int // calls that want the answer
	// done is closed when dec and err are there.
	done chan struct{}
	dec  approvals.Decision
	err  error // the user said yes, but the website is not on the list
}

func (a *siteAsks) isRefused(k siteKey, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refused.has(k, now)
}

// tellOnce reports whether the thread has no line about k yet, and notes that it
// gets one.
func (a *siteAsks) tellOnce(k siteKey, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.told.has(k, now) {
		return false
	}
	a.told.set(k, now)
	return true
}

// SiteBlocked hears that a program of a bot was kept from host. brainKnown is
// false when that could be what its agent needs.
func (e *Engine) SiteBlocked(botID, host string, brainKnown bool) {
	ctx, key := e.ctx, siteKey{botID, host}
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
			e.Log.Error("engine: ask for a website", "bot", botID, "err", err)
		}
		return
	}
	_, full := bot.Permissions.WithSite(host)
	switch {
	case bot.Permissions.Internet == domain.InternetOff:
		// The user knows that it is off. Only an agent that cannot work needs a word.
		if !brainKnown && e.siteAsks.tellOnce(key, e.cfg.Now()) {
			e.tellOfSite(ctx, botID,
				fmt.Sprintf("%s could not reach %s: its internet is off. If its brain needs that address, choose “Only these sites” under Access and add it.", bot.Name, host),
				fmt.Sprintf("A program of yours could not reach %s, because the user turned your internet off.", host))
		}
	case full != nil:
		e.siteListFull(ctx, bot, host, full)
	case e.siteAsks.isRefused(key, e.cfg.Now()):
	default:
		// With five cards open the bot gets none for this one; the next try asks.
		e.siteCard(bot, e.onlyTurn(botID), host, "", false)
	}
}

func (e *Engine) tellOfSite(ctx context.Context, botID, text, forBot string) {
	if err := e.PostLimit(ctx, botID, codeSiteBlocked, text, forBot); err != nil {
		e.Log.Error("engine: tell the user about a website", "bot", botID, "err", err)
	}
}

// siteListFull says it to the user, who alone can make room: once a day for a
// bot, whatever it wants to open.
func (e *Engine) siteListFull(ctx context.Context, bot domain.Bot, host string, why error) {
	if !e.siteAsks.tellOnce(siteKey{botID: bot.ID}, e.cfg.Now()) {
		return
	}
	e.tellOfSite(ctx, bot.ID,
		fmt.Sprintf("%s wants to open %s, but its list of websites is full: %v. Remove some under Access.", bot.Name, host, why),
		siteFull(host, why))
}

func siteFull(host string, why error) string {
	return fmt.Sprintf("%s is not on the list of websites you may open, and the list is full: %v. Only the user can make room, under Access in your settings.", host, why)
}

func siteDenied(host, note string) string {
	s := fmt.Sprintf("The user did not allow the website %s for you. Do not try to reach it in another way.", host)
	if note = strings.TrimSpace(note); note != "" {
		s += fmt.Sprintf(" They wrote: %q", note)
	}
	return s
}

// onlyTurn is the turn of a bot when just one runs: a program does not say
// which session started it.
func (e *Engine) onlyTurn(botID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	turn, n := "", 0
	for _, a := range e.actors {
		if a.BotID != botID {
			continue
		}
		a.mu.Lock()
		if a.turn != nil && !a.turn.cancelled {
			turn, n = a.turn.id, n+1
		}
		a.mu.Unlock()
	}
	if n != 1 {
		return ""
	}
	return turn
}

// siteCard is the card that asks for a website: the one that waits already, or
// a new one. wait says that the caller wants the answer (awaitSite). nil: the
// bot has as many cards open as it may, or the engine has stopped.
func (e *Engine) siteCard(bot domain.Bot, turnID, host, reason string, wait bool) *siteAsk {
	key, a := siteKey{bot.ID, host}, &e.siteAsks
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.open[key]
	if q == nil {
		n := 0
		for k := range a.open {
			if k.botID == bot.ID {
				n++
			}
		}
		if n >= maxSiteCards {
			return nil
		}
		q = &siteAsk{done: make(chan struct{})}
		if !e.spawn(func() { e.runSiteAsk(q, bot, turnID, host, reason) }) {
			return nil
		}
		a.open[key] = q
	}
	if wait {
		q.waiting++
	}
	return q
}

// runSiteAsk asks the user, does what the answer means, and hands it on.
func (e *Engine) runSiteAsk(q *siteAsk, bot domain.Bot, turnID, host, reason string) {
	key, a := siteKey{bot.ID, host}, &e.siteAsks
	dec := e.Approvals.Ask(e.ctx, approvals.SiteRequest(bot.ID, turnID, host, reason))
	ctx := context.WithoutCancel(e.ctx) // an answer that has come counts, also while the engine stops
	var err error
	if dec.Allowed {
		err = e.Sites.Allow(ctx, bot.ID, host)
	}
	denied := dec.Outcome == domain.DecisionDeny
	a.mu.Lock()
	if denied {
		a.refused.set(key, e.cfg.Now())
	}
	delete(a.open, key)
	q.dec, q.err = dec, err
	close(q.done)
	waiting := q.waiting
	a.mu.Unlock()

	switch {
	case err != nil:
		e.Log.Error("engine: put a website on the list of a bot", "bot", bot.ID, "err", err)
		e.tellOfSite(ctx, bot.ID,
			fmt.Sprintf("You allowed %s for %s, but Acorn could not put it on the list: %v. Add it under Access.", host, bot.Name, err),
			siteNotAdded(host, err))
	case waiting > 0:
	case dec.Allowed:
		e.tellSession(e.siteRequest(ctx, bot, dec), &input{kind: domain.TurnBySystem, message: message{text: fmt.Sprintf("The user has now allowed %s for you. If you still need it, try again.", host)}})
	case denied:
		// Nothing to do now, so no turn for it.
		e.TellLater(ctx, bot.ID, siteDenied(host, dec.Answer))
	}
}

// siteRequest is the request behind a decision. It names the session that
// asked; without it the chat of the bot hears the answer.
func (e *Engine) siteRequest(ctx context.Context, bot domain.Bot, dec approvals.Decision) domain.ApprovalRequest {
	r, err := e.Store.ApprovalRequest(ctx, dec.RequestID)
	if err != nil {
		e.Log.Warn("engine: read which session wanted a website", "bot", bot.ID, "err", err)
		return domain.ApprovalRequest{BotID: bot.ID, ThreadID: bot.ThreadID}
	}
	return r
}

func siteNotAdded(host string, err error) string {
	return fmt.Sprintf("The user allowed %s, but Acorn could not put it on the list of websites you may open: %v. It stays closed until the user adds it under Access.", host, err)
}

// awaitSite waits for the answer on a card, for a call that ends with ctx. ok
// is false when the call ended first; the card stays.
func (e *Engine) awaitSite(ctx context.Context, q *siteAsk) (ok bool) {
	select {
	case <-q.done:
		return true
	case <-ctx.Done():
	}
	e.siteAsks.mu.Lock()
	defer e.siteAsks.mu.Unlock()
	select {
	case <-q.done: // the answer was as fast
		return true
	default:
	}
	q.waiting--
	return false
}

// AllowSites checks the websites a tool is about to open, and asks for those
// that are not on the list. It returns why not ("" = go on).
func (e *Engine) AllowSites(ctx context.Context, botID, turnID string, to domain.WebAddresses, reason string) string {
	if len(to.Hosts) == 0 && to.Unclear == "" {
		return ""
	}
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return err.Error()
	}
	if !bot.Permissions.Limited() {
		return ""
	}
	if to.Unclear != "" {
		return fmt.Sprintf("You may open only the websites of a list, and Acorn cannot read which website %q is, so nothing was opened. Write each address by itself and in full, like https://example.com/page.", to.Unclear)
	}
	for _, host := range to.Hosts {
		if why := e.allowSite(ctx, bot, turnID, host, reason); why != "" {
			return why
		}
	}
	return ""
}

func (e *Engine) allowSite(ctx context.Context, bot domain.Bot, turnID, host, reason string) string {
	err := e.Sites.Check(ctx, bot.ID, host)
	if err == nil {
		return ""
	}
	var b *sites.BlockedError
	clean, named := domain.CleanHost(host)
	if !errors.As(err, &b) || b.Off || !named {
		return err.Error()
	}
	if e.siteAsks.isRefused(siteKey{bot.ID, clean}, e.cfg.Now()) {
		return siteDenied(clean, "")
	}
	if _, err := bot.Permissions.WithSite(clean); err != nil {
		e.siteListFull(ctx, bot, clean, err)
		return siteFull(clean, err)
	}
	q := e.siteCard(bot, turnID, clean, reason, true)
	if q == nil {
		return fmt.Sprintf("%s is not on the list of websites you may open, and other requests to the user still wait.", clean)
	}
	switch waited := e.awaitSite(ctx, q); {
	case waited && q.err != nil:
		return siteNotAdded(clean, q.err)
	case waited && q.dec.Allowed:
		// The user can have turned the internet off while the card was open.
		if err := e.Sites.Check(ctx, bot.ID, clean); err != nil {
			return err.Error()
		}
		return ""
	case waited && q.dec.Outcome == domain.DecisionDeny:
		return siteDenied(clean, q.dec.Answer)
	}
	return fmt.Sprintf("%s is not on the list of websites you may open. The user was asked and has not answered. When they do, you hear of it.", clean)
}

const noSearch = "You may open only the websites of a list, so a search of the whole web is off. If the search tool takes allowed_domains, name only websites of your list there. Else open a page of such a website."

// siteStop checks a web tool of the agent itself ("" = go on). may is what the
// bot may do now.
func (h *turnHost) siteStop(ctx context.Context, may domain.BotPermissions, d domain.ToolCallData, reason string) string {
	if !may.Limited() {
		return ""
	}
	var in struct {
		Query   string   `json:"query"`
		Domains []string `json:"allowed_domains"`
	}
	_ = json.Unmarshal(d.Input, &in) // what has neither is a search of the whole web, unless it names a page
	page := d.Subject()
	// What a search looks for can be an address, and is still not the page it opens.
	if in.Query == "" || page != "" {
		to := domain.ReadWebAddresses(d.Input)
		if len(to.Hosts) == 0 && to.Unclear == "" {
			to = domain.ReadWebAddresses(domain.MustJSON(map[string]string{"link": page}))
		}
		if len(to.Hosts) > 0 || to.Unclear != "" {
			return h.a.e.AllowSites(ctx, h.bot.ID, h.turnID, to, reason)
		}
	}
	if len(in.Domains) == 0 {
		return noSearch
	}
	for _, name := range in.Domains {
		if err := h.a.e.Sites.Check(ctx, h.bot.ID, strings.TrimPrefix(name, "*.")); err != nil {
			return noSearch
		}
	}
	return ""
}
