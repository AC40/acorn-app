package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"acorn/internal/agents"
	"acorn/internal/api"
	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/gateway"
	"acorn/internal/native"
	"acorn/internal/outside"
	"acorn/internal/store"
	"acorn/internal/vault"
)

// convert maps between the mirrored JSON types of the service packages and
// the domain package (same JSON shape).
func convert[T any](v any) T {
	var out T
	b, err := json.Marshal(v)
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func status(s, def int) int {
	if s == 0 {
		return def
	}
	return s
}

// apiErr turns the service errors of agents, native and gateway into API
// errors with texts for people.
func apiErr(err error) error {
	if err == nil {
		return nil
	}
	var ae *agents.Error
	if errors.As(err, &ae) {
		return &api.Error{Status: status(ae.Status, 400), Code: ae.Code, Message: ae.Message, Hint: ae.Hint}
	}
	var ne *native.Error
	if errors.As(err, &ne) {
		return &api.Error{Status: status(ne.Status, 400), Code: ne.Code, Message: ne.Message, Hint: ne.Hint}
	}
	var he *gateway.HumanError
	if errors.As(err, &he) {
		return &api.Error{Status: 502, Code: "connection_error", Message: he.Message, Hint: he.Hint}
	}
	return err
}

// --- agents ---

// agentService adapts agents.Service to api.AgentService.
type agentService struct{ s *agents.Service }

func (a agentService) ListAgents(ctx context.Context) ([]domain.AgentInfo, error) {
	list, err := a.s.List(ctx)
	return convert[[]domain.AgentInfo](list), apiErr(err)
}

func (a agentService) InstallAgent(ctx context.Context, id string) error {
	_, err := a.s.Install(ctx, id)
	return apiErr(err)
}

func (a agentService) UpdateAgent(ctx context.Context, id string) error {
	_, err := a.s.Update(ctx, id)
	return apiErr(err)
}

func (a agentService) CheckAgentUpdates(ctx context.Context) ([]domain.AgentInfo, error) {
	list, err := a.s.CheckUpdates(ctx)
	return convert[[]domain.AgentInfo](list), apiErr(err)
}

func (a agentService) StartLogin(ctx context.Context, id, method string) (domain.LoginFlow, error) {
	f, err := a.s.StartLogin(ctx, id, method)
	return convert[domain.LoginFlow](f), apiErr(err)
}

func (a agentService) LoginFlow(ctx context.Context, id string) (domain.LoginFlow, error) {
	f, err := a.s.Login(id)
	if err != nil {
		return domain.LoginFlow{}, store.ErrNotFound
	}
	return convert[domain.LoginFlow](f), nil
}

func (a agentService) LoginInput(ctx context.Context, id, text string) error {
	if _, err := a.s.Login(id); err != nil {
		return store.ErrNotFound
	}
	_, err := a.s.LoginInput(id, text)
	return apiErr(err)
}

func (a agentService) CancelLogin(ctx context.Context, id string) error {
	if _, err := a.s.Login(id); err != nil {
		return store.ErrNotFound
	}
	_, err := a.s.CancelLogin(id)
	return apiErr(err)
}

func (a agentService) Logout(ctx context.Context, id string) error {
	return apiErr(a.s.Logout(ctx, id))
}

func (a agentService) UninstallAgent(ctx context.Context, id string) error {
	return apiErr(a.s.Uninstall(ctx, id))
}

func (a agentService) AgentModels(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	ms, err := a.s.Models(ctx, id, false)
	return convert[[]domain.ModelInfo](ms), apiErr(err)
}

// --- providers ---

// providerService adapts native.ProviderService to api.ProviderService.
type providerService struct {
	s *native.ProviderService
	// changed hears of a new key or address.
	changed func(kind, id string)
}

func (p providerService) ListProviders(ctx context.Context) ([]domain.ProviderInfo, error) {
	list, err := p.s.List(ctx)
	return convert[[]domain.ProviderInfo](list), apiErr(err)
}

func (p providerService) PutProvider(ctx context.Context, id string, in domain.ProviderInput) (domain.ProviderInfo, error) {
	info, err := p.s.Put(ctx, id, native.ProviderInput{APIKey: in.APIKey, BaseURL: in.BaseURL, Name: in.Name, Enabled: in.Enabled})
	if err == nil && p.changed != nil {
		p.changed("api", id)
	}
	return convert[domain.ProviderInfo](info), apiErr(err)
}

func (p providerService) DeleteProvider(ctx context.Context, id string) error {
	return apiErr(p.s.Delete(ctx, id))
}

func (p providerService) ProviderModels(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	ms, err := p.s.Models(ctx, id, false)
	return convert[[]domain.ModelInfo](ms), apiErr(err)
}

// keyStore keeps provider records in the store; keys are sealed there.
type keyStore struct{ st *store.Store }

func (k keyStore) record(ctx context.Context, p domain.Provider) (native.ProviderRecord, error) {
	key, err := k.st.ProviderKey(ctx, p.ID)
	if err != nil {
		return native.ProviderRecord{}, err
	}
	return native.ProviderRecord{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, APIKey: key,
		Enabled: p.Enabled, UpdatedAt: p.UpdatedAt}, nil
}

func (k keyStore) ListProviders(ctx context.Context) ([]native.ProviderRecord, error) {
	ps, err := k.st.Providers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]native.ProviderRecord, 0, len(ps))
	for _, p := range ps {
		r, err := k.record(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (k keyStore) GetProvider(ctx context.Context, id string) (native.ProviderRecord, bool, error) {
	p, err := k.st.Provider(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return native.ProviderRecord{}, false, nil
	}
	if err != nil {
		return native.ProviderRecord{}, false, err
	}
	r, err := k.record(ctx, p)
	return r, err == nil, err
}

func (k keyStore) PutProvider(ctx context.Context, rec native.ProviderRecord) error {
	created := rec.UpdatedAt
	if old, err := k.st.Provider(ctx, rec.ID); err == nil {
		created = old.CreatedAt
	}
	if created.IsZero() {
		created = domain.Now()
	}
	key := rec.APIKey
	return k.st.PutProvider(ctx, domain.Provider{ID: rec.ID, Name: rec.Name, Kind: rec.Kind, BaseURL: rec.BaseURL,
		Enabled: rec.Enabled, CreatedAt: created, UpdatedAt: rec.UpdatedAt}, &key)
}

func (k keyStore) DeleteProvider(ctx context.Context, id string) error {
	err := k.st.DeleteProvider(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// --- connections (gateway) ---

func toGatewayNV(list []domain.NameValue) []gateway.NameValue {
	out := make([]gateway.NameValue, 0, len(list))
	for _, nv := range list {
		out = append(out, gateway.NameValue{Name: nv.Name, Value: domain.Deref(nv.Value), SecretRef: domain.Deref(nv.SecretRef)})
	}
	return out
}

func toGatewayConn(c domain.Connection) gateway.Connection {
	return gateway.Connection{ID: c.ID, Name: c.Name, Transport: c.Transport, URL: domain.Deref(c.URL),
		Headers: toGatewayNV(c.Headers), Command: domain.Deref(c.Command), Args: c.Args, Env: toGatewayNV(c.Env)}
}

func fromGatewayNV(list []gateway.NameValue) []domain.NameValue {
	if len(list) == 0 {
		return nil
	}
	out := make([]domain.NameValue, 0, len(list))
	for _, nv := range list {
		d := domain.NameValue{Name: nv.Name}
		if nv.SecretRef != "" {
			d.SecretRef = domain.Ptr(nv.SecretRef)
		} else {
			d.Value = domain.Ptr(nv.Value)
		}
		out = append(out, d)
	}
	return out
}

// connectionService implements api.ConnectionService and the gateway hooks.
type connectionService struct {
	st     *store.Store
	bus    events.Publisher
	gw     *gateway.Service
	tokens *auth.BotTokens
	appr   *approvals.Service
	eng    *engine.Engine
	// signIns shows the cards for expired sign-ins (nil before New is done).
	signIns *signIns
}

func (c *connectionService) TestConnection(ctx context.Context, id string) (domain.Connection, error) {
	conn, err := c.st.Connection(ctx, id)
	if err != nil {
		return conn, err
	}
	tctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	st := c.gw.Test(tctx, toGatewayConn(conn))
	return c.applyStatus(ctx, id, st)
}

// applyStatus stores a gateway status on the connection record.
func (c *connectionService) applyStatus(ctx context.Context, id string, st gateway.Status) (domain.Connection, error) {
	conn, err := c.st.Connection(ctx, id)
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
		conn.Tools = make([]domain.ConnectionTool, 0, len(st.Tools))
		for _, t := range st.Tools {
			conn.Tools = append(conn.Tools, domain.ConnectionTool{Name: t.Name, Description: t.Description, ReadOnly: t.ReadOnly, Destructive: t.Destructive})
		}
	}
	msg := strings.TrimSpace(strings.TrimSpace(st.Error + " " + st.Hint))
	if st.State == "ok" {
		conn.LastError = nil
	} else if st.Error != "" {
		conn.LastError = domain.Ptr(msg)
	}
	conn.UpdatedAt = domain.Now()
	if err := c.st.UpdateConnection(ctx, conn); err != nil {
		return conn, err
	}
	return conn, nil
}

func (c *connectionService) onStatus(id string, st gateway.Status) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := c.applyStatus(ctx, id, st)
	if err == nil {
		c.bus.Publish(events.TypeConnection, conn)
	}
	if st.State == "ok" && c.signIns != nil {
		c.signIns.signedIn(id) // also when it works again by another way
	}
}

func (c *connectionService) StartOAuth(ctx context.Context, id, loopback, returnURL string) (api.OAuthStart, error) {
	conn, err := c.st.Connection(ctx, id)
	if err != nil {
		return api.OAuthStart{}, err
	}
	start, err := c.gw.StartOAuthVia(ctx, toGatewayConn(conn), loopback)
	if err != nil {
		return api.OAuthStart{}, apiErr(err)
	}
	if returnURL != "" {
		c.gw.SetOAuthReturn(start.State, returnURL)
	}
	return api.OAuthStart{URL: start.URL, State: start.State, Callback: start.Callback}, nil
}

func (c *connectionService) FinishOAuth(ctx context.Context, answer url.Values) (string, error) {
	id, err := c.gw.FinishOAuth(ctx, answer)
	return id, apiErr(err)
}

func (c *connectionService) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	c.gw.OAuthCallbackHandler().ServeHTTP(w, r)
}

func (c *connectionService) Invalidate(id string) { c.gw.Invalidate(id) }

func (c *connectionService) Removing(ctx context.Context, id string) {
	conn, err := c.st.Connection(ctx, id)
	if err != nil {
		return
	}
	c.gw.ReleaseLocalT3(ctx, toGatewayConn(conn))
	_ = c.st.DeleteSetting(ctx, toolListKey(id))
}

func (c *connectionService) Catalog(ctx context.Context) ([]domain.ConnectionTemplate, error) {
	var out []domain.ConnectionTemplate
	for _, t := range c.gw.Templates() {
		in := domain.ConnectionInput{Name: t.Name, Transport: t.Transport, Args: t.Args,
			Headers: fromGatewayNV(t.Headers), Env: fromGatewayNV(t.Env)}
		if in.Transport == "sse" {
			in.Transport = "http"
		}
		if t.URL != "" {
			in.URL = domain.Ptr(t.URL)
		}
		if t.Command != "" {
			in.Command = domain.Ptr(t.Command)
		}
		secrets := []string{}
		needs := []domain.TemplateNeed{}
		for _, n := range t.Needs {
			if n.Kind == "secret" && n.ID != "" {
				secrets = append(secrets, n.ID)
			}
			need := domain.TemplateNeed{Kind: n.Kind, Label: n.Label, Description: n.Description}
			if n.ID != "" {
				need.ID = domain.Ptr(n.ID)
			}
			if n.URL != "" {
				need.URL = domain.Ptr(n.URL)
			}
			needs = append(needs, need)
		}
		tpl := domain.ConnectionTemplate{ID: t.ID, Name: t.Name, Description: t.Description, Input: in,
			Auth: t.Auth, Secrets: secrets, Needs: needs}
		if t.DocsURL != "" {
			tpl.DocsURL = domain.Ptr(t.DocsURL)
		}
		out = append(out, tpl)
	}
	return out, nil
}

// --- gateway hooks ---

func (c *connectionService) hooks() gateway.Hooks {
	return gateway.Hooks{
		Lookup:        c.lookup,
		Authenticate:  c.authenticate,
		Approve:       c.approve,
		FromOutside:   c.fromOutside,
		ResolveSecret: c.resolveSecret,
		BotSecrets:    c.botSecrets,
		Tokens:        tokenStore{c.st},
		OnStatus:      c.onStatus,
		SignIn:        func(ctx context.Context, in gateway.SignInRequest) (bool, string) { return c.signIns.ask(ctx, in) },
		OnSignedIn:    func(id string) { c.signIns.signedIn(id) },
		SaveTools:     c.saveTools,
		LoadTools:     c.loadTools,
	}
}

func (c *connectionService) lookup(ctx context.Context, botID, connID string) (gateway.Connection, error) {
	conn, err := c.st.Connection(ctx, connID)
	if err != nil {
		return gateway.Connection{}, gateway.ErrNotFound
	}
	bot, err := c.st.Bot(ctx, botID)
	if err != nil || !engine.ConnectionAttached(conn, bot) {
		return gateway.Connection{}, gateway.ErrNotFound
	}
	return toGatewayConn(conn), nil
}

func (c *connectionService) authenticate(ctx context.Context, botID, token string) error {
	id, err := c.tokens.Verify(ctx, token)
	if err != nil {
		return err
	}
	if id != botID {
		return errors.New("the token belongs to another bot")
	}
	return nil
}

// previewArgs picks the URL, command or path out of tool arguments, for
// approval rules and the card.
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

func (c *connectionService) turnOf(ctx context.Context, in gateway.ApprovalInput) string {
	if in.TurnID == "" && c.eng != nil {
		return c.eng.CurrentTurn(engine.CallerKey(ctx, in.BotID, in.GroupID, in.TaskID))
	}
	return in.TurnID
}

// fromOutside fences what a connection returns. A browser is named by the
// page it goes to, so that the check knows which sites the bot has read.
func (c *connectionService) fromOutside(ctx context.Context, in gateway.ApprovalInput) (begin, end string) {
	src := outside.Source{Kind: "connection", Label: in.ConnectionName, BotID: in.BotID, TurnID: c.turnOf(ctx, in)}
	if u, err := url.Parse(previewArgs(in.Args)); err == nil && u.Hostname() != "" {
		src.Kind, src.Label = "web", strings.ToLower(u.Hostname())
	}
	return outside.Fence(ctx, src)
}

func (c *connectionService) approve(ctx context.Context, in gateway.ApprovalInput) (bool, string) {
	turnID := c.turnOf(ctx, in)
	title := in.ConnectionName + ": " + in.Tool
	if in.Annotations.Title != "" {
		title = in.ConnectionName + ": " + in.Annotations.Title
	}
	d := c.appr.Check(ctx, approvals.Request{
		BotID: in.BotID, TurnID: turnID, Kind: "mcp", Server: in.ConnectionName, Tool: in.Tool,
		Title: title, Input: in.Args, Preview: previewArgs(in.Args),
		ReadOnly: in.Annotations.ReadOnlyHint, Destructive: in.Annotations.DestructiveHint,
	})
	// {{secret:NAME}} placeholders send a secret value to the connection.
	// Unless a person just approved this very call (the card showed the
	// placeholders), that is a secret request of its own: balanced and
	// careful ask unless a rule allows it.
	if names := placeholderNames(in.Args); d.Allowed && len(names) > 0 &&
		(d.Outcome == approvals.OutcomeRule || d.Outcome == approvals.OutcomePreset || d.Outcome == approvals.OutcomeReview) {
		word := "secret"
		if len(names) > 1 {
			word = "secrets"
		}
		d = c.appr.Check(ctx, approvals.Request{
			BotID: in.BotID, TurnID: turnID, Kind: approvals.KindSecret, Server: in.ConnectionName, Tool: in.Tool,
			Title:   fmt.Sprintf("Send %s %s to %s: %s", word, strings.Join(names, ", "), in.ConnectionName, in.Tool),
			Input:   domain.MustJSON(map[string]any{"names": names, "connection": in.ConnectionName, "tool": in.Tool}),
			Preview: previewArgs(in.Args),
		})
	}
	if d.Allowed {
		return true, ""
	}
	switch d.Outcome {
	case approvals.OutcomeReview:
		return false, d.DenialText()
	case approvals.OutcomeExpired:
		return false, "nobody answered in time"
	case approvals.OutcomeCancelled:
		return false, "the turn was stopped"
	}
	return false, d.Answer
}

// placeholderNames lists the secrets the gateway would put into args, the
// same way it expands them (vault.ExpandJSON), sorted.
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

func (c *connectionService) resolveSecret(ctx context.Context, botID, name string) (string, error) {
	x, err := c.st.Secret(ctx, name)
	if err != nil {
		return "", errors.New("there is no secret named " + name)
	}
	if botID != "" {
		bot, err := c.st.Bot(ctx, botID)
		if err != nil {
			return "", err
		}
		if !domain.SecretAllowed(x, bot) {
			return "", errors.New("this bot may not use the secret " + name)
		}
	}
	return c.st.SecretValue(ctx, x.ID, domain.Now())
}

func (c *connectionService) botSecrets(ctx context.Context, botID string) (map[string]string, error) {
	bot, err := c.st.Bot(ctx, botID)
	if err != nil {
		return nil, err
	}
	all, err := c.st.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, x := range all {
		if !domain.SecretAllowed(x, bot) {
			continue
		}
		v, err := c.st.SecretValue(ctx, x.ID, time.Time{})
		if err == nil {
			out[x.Name] = v
		}
	}
	return out, nil
}

// tokenStore keeps OAuth state sealed on the connection record.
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
