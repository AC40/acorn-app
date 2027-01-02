package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/gateway"
	"acorn/internal/notify"
	"acorn/internal/outside"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/vault"
)

type Deps struct {
	Store     *store.Store
	Bus       events.Publisher
	Tokens    *auth.BotTokens
	Approvals *approvals.Service
	Engine    *engine.Engine
	Writer    *threads.Writer
	Notify    *notify.Service
	Routines  *routines.Service
	Log       *slog.Logger
}

type Service struct {
	Deps
	Gateway *gateway.Service
	signIns *signIns
}

func New(ctx context.Context, d Deps, o gateway.Options) (*Service, error) {
	deps.Check("connections", d)
	c := &Service{Deps: d}
	var err error
	if c.signIns, err = newSignIns(ctx, d); err != nil {
		return nil, err
	}
	c.Gateway = gateway.New(o, c.hooks())
	return c, nil
}

func (c *Service) TestConnection(ctx context.Context, id string) (domain.Connection, error) {
	conn, err := c.Store.Connection(ctx, id)
	if err != nil {
		return conn, err
	}
	tctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	st := c.Gateway.Test(tctx, conn)
	return c.applyStatus(ctx, id, st)
}

func (c *Service) applyStatus(ctx context.Context, id string, st gateway.Status) (domain.Connection, error) {
	conn, err := c.Store.Connection(ctx, id)
	if err != nil {
		return conn, err
	}
	if st.State != "" {
		conn.Status = st.State
	}
	if st.Auth != "" && (st.Auth == "oauth" || conn.Auth != "oauth") {
		conn.Auth = st.Auth
	}
	if st.State == "ok" || len(st.Tools) > 0 {
		conn.Tools = st.Tools
	}
	msg := strings.TrimSpace(strings.TrimSpace(st.Error + " " + st.Hint))
	if st.State == "ok" {
		conn.LastError = nil
	} else if st.Error != "" {
		conn.LastError = domain.Ptr(msg)
	}
	conn.UpdatedAt = domain.Now()
	if err := c.Store.SetConnectionStatus(ctx, conn); err != nil {
		return conn, err
	}
	return c.Store.Connection(ctx, id)
}

func (c *Service) onStatus(id string, st gateway.Status) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := c.applyStatus(ctx, id, st)
	if err == nil {
		c.Bus.Publish(events.TypeConnection, conn)
	}
	if st.State == "ok" {
		c.signIns.signedIn(id)
	}
}

type OAuthStart struct {
	URL      string `json:"url"`
	State    string `json:"state"`
	Callback string `json:"callback"`
}

func (c *Service) StartOAuth(ctx context.Context, id, loopback, returnURL string) (OAuthStart, error) {
	conn, err := c.Store.Connection(ctx, id)
	if err != nil {
		return OAuthStart{}, err
	}
	start, err := c.Gateway.StartOAuth(ctx, conn, loopback)
	if err != nil {
		return OAuthStart{}, err
	}
	if returnURL != "" {
		c.Gateway.SetOAuthReturn(start.State, returnURL)
	}
	return OAuthStart{URL: start.URL, State: start.State, Callback: start.Callback}, nil
}

func (c *Service) FinishOAuth(ctx context.Context, answer url.Values) (string, error) {
	id, err := c.Gateway.FinishOAuth(ctx, answer)
	return id, err
}

func (c *Service) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	c.Gateway.OAuthCallbackHandler().ServeHTTP(w, r)
}

func (c *Service) Invalidate(id string) { c.Gateway.Invalidate(id) }

func (c *Service) Removing(ctx context.Context, id string) {
	conn, err := c.Store.Connection(ctx, id)
	if err != nil {
		return
	}
	c.Gateway.ReleaseLocalT3(ctx, conn)
	_ = c.Store.DeleteSetting(ctx, toolListKey(id))
}

func (c *Service) Catalog(ctx context.Context) ([]domain.ConnectionTemplate, error) {
	return c.Gateway.Templates(), nil
}

func (c *Service) hooks() gateway.Hooks {
	return gateway.Hooks{
		Lookup:        c.lookup,
		Authenticate:  c.Authenticate,
		Approve:       c.approve,
		FromOutside:   c.fromOutside,
		ResolveSecret: c.resolveSecret,
		BotSecrets:    c.botSecrets,
		Tokens:        tokenStore{c.Store},
		OnStatus:      c.onStatus,
		SignIn:        c.signIns.ask,
		OnSignedIn:    c.signIns.signedIn,
		SaveTools:     c.saveTools,
		LoadTools:     c.loadTools,
	}
}

func (c *Service) lookup(ctx context.Context, botID, connID string) (domain.Connection, error) {
	conn, err := c.Store.Connection(ctx, connID)
	if err != nil {
		return domain.Connection{}, gateway.ErrNotFound
	}
	bot, err := c.Store.Bot(ctx, botID)
	if err != nil || !domain.ConnectionAttached(conn, bot) {
		return domain.Connection{}, gateway.ErrNotFound
	}
	return conn, nil
}

func (c *Service) Authenticate(ctx context.Context, botID, token string) error {
	id, err := c.Tokens.Verify(ctx, token)
	if err != nil {
		return err
	}
	if id != botID {
		return errors.New("the token belongs to another bot")
	}
	return nil
}

func previewArgs(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"url", "command", "cmd", "path", "query", "element"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func (c *Service) turnOf(ctx context.Context, in gateway.ApprovalInput) string {
	if in.TurnID == "" {
		return c.Engine.CurrentTurn(in.Session)
	}
	return in.TurnID
}

func (c *Service) fromOutside(ctx context.Context, in gateway.ApprovalInput) (begin, end string) {
	src := outside.Source{Kind: "connection", Label: in.ConnectionName, BotID: in.BotID, TurnID: c.turnOf(ctx, in)}
	hosts := domain.ReadWebAddresses(in.Args).Hosts
	if len(hosts) == 0 {
		c.Approvals.MarkOutside(ctx, src)
		return outside.FencePartsWithoutMark(src.Label)
	}
	for i, h := range hosts {
		hosts[i] = strings.ToLower(h)
		src.Kind, src.Label = "web", hosts[i]
		c.Approvals.MarkOutside(ctx, src)
	}
	return outside.FencePartsWithoutMark(strings.Join(hosts, ", "))
}

func (c *Service) approve(ctx context.Context, in gateway.ApprovalInput) (bool, string) {
	turnID := c.turnOf(ctx, in)
	title := in.ConnectionName + ": " + in.Tool
	if in.Annotations.Title != "" {
		title = in.ConnectionName + ": " + in.Annotations.Title
	}
	req := approvals.Request{
		BotID: in.BotID, TurnID: turnID, Kind: approvals.KindMCP, Server: in.ConnectionName, Tool: in.Tool,
		Title: title, Input: in.Args, Preview: previewArgs(in.Args),
		ReadOnly: in.Annotations.ReadOnlyHint, Destructive: in.Annotations.DestructiveHint,
	}
	d, forbidden := c.Approvals.Forbidden(ctx, req)
	if !forbidden {
		if why := c.Engine.AllowSites(ctx, in.BotID, turnID, c.foreignSites(ctx, in), ""); why != "" {
			return false, why
		}
		d = c.Approvals.Check(ctx, req)
	}
	if names := placeholderNames(in.Args); d.Allowed && len(names) > 0 && !d.ByPerson() {
		word := "secret"
		if len(names) > 1 {
			word = "secrets"
		}
		d = c.Approvals.Check(ctx, approvals.Request{
			BotID: in.BotID, TurnID: turnID, Kind: approvals.KindSecret, Server: in.ConnectionName, Tool: in.Tool,
			Title:   fmt.Sprintf("Send %s %s to %s: %s", word, strings.Join(names, ", "), in.ConnectionName, in.Tool),
			Input:   domain.MustJSON(map[string]any{"names": names, "connection": in.ConnectionName, "tool": in.Tool}),
			Preview: previewArgs(in.Args), HidesPart: !approvals.ShownInFull(req),
		})
	}
	if d.Allowed {
		return true, ""
	}
	text := "The user did not allow this call."
	switch d.Outcome {
	case approvals.OutcomeReview:
		return false, d.DenialText()
	case approvals.OutcomeExpired:
		return false, text + " Reason: nobody answered in time"
	case approvals.OutcomeCancelled:
		return false, text + " Reason: the turn was stopped"
	}
	if d.Answer != "" {
		text += " Reason: " + d.Answer
	}
	return false, text
}

func placeholderNames(args json.RawMessage) []string {
	used := map[string]string{}
	_, _ = vault.ExpandJSON(context.Background(), args, func(context.Context, string) (string, error) { return "", nil }, used)
	names := make([]string, 0, len(used))
	for n := range used {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (c *Service) resolveSecret(ctx context.Context, botID, name string) (string, error) {
	if botID == "" {
		v, err := c.Store.SecretValue(ctx, name, domain.Now())
		if errors.Is(err, store.ErrNotFound) {
			err = errors.New("there is no secret named " + name)
		}
		return v, err
	}
	bot, err := c.Store.Bot(ctx, botID)
	if err != nil {
		return "", err
	}
	return c.Store.SecretForBot(ctx, bot, name)
}

func (c *Service) botSecrets(ctx context.Context, botID string) (map[string]string, error) {
	bot, err := c.Store.Bot(ctx, botID)
	if err != nil {
		return nil, err
	}
	return c.Store.SecretsOfBot(ctx, bot)
}

type tokenStore struct{ st *store.Store }

func (t tokenStore) LoadOAuth(ctx context.Context, id string) (*gateway.OAuthState, error) {
	b, err := t.st.ConnectionOAuth(ctx, id)
	if err != nil || len(b) == 0 {
		if errors.Is(err, store.ErrNotFound) {
			err = nil
		}
		return nil, err
	}
	var st gateway.OAuthState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (t tokenStore) SaveOAuth(ctx context.Context, id string, st *gateway.OAuthState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return t.st.SetConnectionOAuth(ctx, id, b)
}

func (t tokenStore) DeleteOAuth(ctx context.Context, id string) error {
	err := t.st.SetConnectionOAuth(ctx, id, nil)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

func (c *Service) DismissSignIn(ctx context.Context, itemID string) (domain.Item, error) {
	return c.signIns.dismiss(ctx, itemID)
}

func toolListKey(connID string) string { return "conn_tools:" + connID }

func (c *Service) saveTools(connID string, list []byte) {
	ctx := context.Background()
	if old, err := c.Store.Setting(ctx, toolListKey(connID)); err == nil && old == string(list) {
		return
	}
	_ = c.Store.SetSetting(ctx, toolListKey(connID), string(list))
}

func (c *Service) ToolNames(ctx context.Context, connID string) []string {
	var list []struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(c.loadTools(ctx, connID), &list)
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = t.Name
	}
	return out
}

func (c *Service) loadTools(ctx context.Context, connID string) []byte {
	v, _ := c.Store.Setting(ctx, toolListKey(connID))
	return []byte(v)
}
