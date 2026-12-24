// Package acorntools is the Acorn tool set every bot gets (memory, bots,
// routines, user, secrets, computer, files). It implements tools.Provider;
// the MCP layer serves the tools at /mcp/bots/{botId}.
package acorntools

import (
	"acorn/internal/appsources"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/outside"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usage"
	"acorn/internal/vault"
)

// BotManager creates and changes bots (bots.Service).
type BotManager interface {
	Create(ctx context.Context, in domain.BotInput) (domain.Bot, error)
	Update(ctx context.Context, id string, in domain.BotInput) (domain.Bot, error)
	Delete(ctx context.Context, id string) error
	List(ctx context.Context) ([]domain.Bot, error)
	Get(ctx context.Context, idOrHandle string) (domain.Bot, error)
}

// Messenger sends bot-to-bot messages (engine.Engine).
type Messenger interface {
	SendBotMessage(ctx context.Context, fromBotID, to, text string, expectReply bool) (domain.Item, error)
	BotReply(ctx context.Context, botID, toItemID, text string) (domain.Item, error)
	CurrentTurn(botID string) string
	// CurrentTrigger is the kind of input the bot is working on
	// ("user", "bot", "routine", "system") or "" when idle.
	CurrentTrigger(botID string) string
	// CurrentInputItem is the item of the input the bot is working on
	// ("" when idle).
	CurrentInputItem(botID string) string
}

// Approver checks and asks (approvals.Service).
type Approver interface {
	MarkOutside(ctx context.Context, src outside.Source)
	CheckOutside(ctx context.Context, req approvals.Request) approvals.Decision
	Check(ctx context.Context, req approvals.Request) approvals.Decision
	Reading(ctx context.Context, botID, turnID string) (from []string, userTurn bool)
	OwnWords(ctx context.Context, botID, turnID, text string) bool
	UserWrote(ctx context.Context, botID, turnID string, what *regexp.Regexp) bool
	ByRule(ctx context.Context, req approvals.Request) (approvals.Decision, bool)
	Opinion(ctx context.Context, req approvals.Request, from []string, note string) bool
	Ask(ctx context.Context, req approvals.Request) approvals.Decision
	// ReadOutside returns when a bot first read text of others.
	ReadOutside(ctx context.Context, botID string) (since time.Time, ok bool)
	// MarkKept marks a session that reads what its bot kept from earlier work.
	MarkKept(ctx context.Context, session string, src outside.Source) bool
	// PassMarks gives a session, or something it wrote, the marks of another.
	PassMarks(ctx context.Context, from, to, botID string)
}

// Computer runs actions on client devices (computer.Broker).
type Computer interface {
	Devices(ctx context.Context) ([]domain.Device, error)
	Pick(ctx context.Context, ref string) (domain.Device, error)
	Do(ctx context.Context, deviceID, botID, botName, action string, params any, timeout timeDuration) (json.RawMessage, error)
}

// Deps are the services the tools use.
type Deps struct {
	Store     *store.Store
	Memory    *memory.Service
	Bots      BotManager
	Messenger Messenger
	Routines  *routines.Service
	Apps      *appsources.Service
	Notify    *notify.Service
	Approvals Approver
	Computer  Computer // nil = no computer tools
	Files     *files.Manager
	Skills    *skills.Library      // nil = no skill tools
	Threads   *threads.Writer      // nil = no react tool
	Usage     *usage.Service       // nil = no read_usage tool
	Limits    *usage.LimitsService // nil = no plan limits in read_usage
	Groups    GroupManager         // nil = bots cannot create or change groups
	Pages     *pages.Service       // nil = no page tools
	Tasks     TaskManager          // nil = no background tasks
	Sessions  Sessions             // nil = running sessions go on after a "forget this"
	// Attach turns uploads into prompt content for a bot (engine.Engine).
	// nil = answers of the user carry no files.
	Attach func(ctx context.Context, bot domain.Bot, atts []domain.AttachmentRef) []runtime.ContentBlock
	// Extra adds tools that other services own (the email tools of
	// internal/channels). Optional.
	Extra tools.Provider
}

// Provider implements tools.Provider.
type Provider struct{ Deps }

// New returns a provider.
func New(d Deps) *Provider { return &Provider{Deps: d} }

var _ tools.Provider = (*Provider)(nil)

// ToolsFor returns the tools of one bot; the set depends on its permissions
// and on what is turned off.
func (p *Provider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	bot, err := p.Store.Bot(ctx, botID)
	if err != nil {
		return nil, err
	}
	off := features.Off(ctx, p.Store)
	has := func(f string) bool { return !slices.Contains(off, f) }
	var out []tools.Tool
	out = append(append(out, p.memoryTools()...), p.forgetTool())
	if has(features.Routines) {
		out = append(out, p.routineTools(bot)...)
	}
	out = append(out, p.userTools()...)
	if p.Approvals != nil {
		out = append(out, p.askTools()...)
	}
	out = append(out, p.miscTools()...)
	out = append(out, p.historyTools()...)
	if p.Skills != nil && has(features.Skills) {
		out = append(out, p.skillTools()...)
	}
	if p.Threads != nil && p.Files != nil {
		out = append(out, p.fileTools(p.Pages != nil && has(features.Pages))...)
	}
	if p.Pages != nil && has(features.Pages) {
		out = append(out, p.pageTools()...)
		out = append(out, p.pageDataTools()...)
	}
	if p.Usage != nil {
		out = append(out, p.usageTools(bot)...)
	}
	if bot.Permissions.MessageBots || bot.Permissions.ManageBots {
		out = append(out, p.botTools(bot)...)
	}
	out = append(out, p.groupTools(bot)...)
	if p.Tasks != nil && has(features.Tasks) {
		out = append(out, p.taskTools(bot)...)
	}
	if p.Tasks != nil && tools.IsFront(tools.SideOf(ctx)) {
		out = append(out, p.workTools()...)
	}
	if bot.Permissions.UseComputer && p.Computer != nil {
		out = append(out, p.computerTools()...)
	}
	if p.Extra != nil {
		more, err := p.Extra.ToolsFor(ctx, botID)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	for i := range out {
		out[i] = p.withoutForgotten(out[i])
	}
	return out, nil
}

// --- helpers ---

// callBot returns the calling bot as it acts in this call, and the engine's
// key of its session. A call from the bot's session in a group (GroupID,
// checked for membership) acts in the group's thread.
func (p *Provider) callBot(ctx context.Context, call tools.Call) (domain.Bot, string, error) {
	bot, err := p.Store.Bot(ctx, call.BotID)
	if err != nil {
		return bot, call.BotID, err
	}
	if g, ok := p.callGroup(ctx, call); ok {
		bot.ThreadID = g.ThreadID
		return bot, call.BotID + "@" + g.ID, nil
	}
	if t, ok := p.callTask(ctx, call); ok {
		bot.ThreadID = t.ThreadID
		return bot, call.BotID + "#" + t.ID, nil
	}
	if s, ok := p.callSide(ctx, call); ok {
		bot.ThreadID = s.ThreadID
		return bot, call.Session(), nil
	}
	if tools.IsFront(call.SideID) {
		return bot, call.Session(), nil
	}
	return bot, tools.SessionOf(call.BotID, call.RoutineID), nil
}

// callGroup returns the group of a call when the bot is a member of it.
func (p *Provider) callGroup(ctx context.Context, call tools.Call) (domain.Group, bool) {
	if call.GroupID == "" {
		return domain.Group{}, false
	}
	g, err := p.Store.Group(ctx, call.GroupID)
	if err != nil {
		return g, false
	}
	for _, m := range g.MemberIDs {
		if m == call.BotID {
			return g, true
		}
	}
	return g, false
}

// sessionKey is the engine key of the calling session (see callBot).
func (p *Provider) sessionKey(ctx context.Context, call tools.Call) string {
	if g, ok := p.callGroup(ctx, call); ok {
		return call.BotID + "@" + g.ID
	}
	if t, ok := p.callTask(ctx, call); ok {
		return call.BotID + "#" + t.ID
	}
	if _, ok := p.callSide(ctx, call); ok || tools.IsFront(call.SideID) {
		return call.Session()
	}
	return tools.SessionOf(call.BotID, call.RoutineID)
}

// callSide returns the side chat of a call when it belongs to the bot.
func (p *Provider) callSide(ctx context.Context, call tools.Call) (store.SideRecord, bool) {
	if call.SideID == "" {
		return store.SideRecord{}, false
	}
	s, err := p.Store.Side(ctx, call.SideID)
	return s, err == nil && s.BotID == call.BotID
}

// searchScope limits a history search to the thread of the call.
func searchScope(key string, call tools.Call, bot domain.Bot, f store.SearchFilter) store.SearchFilter {
	if strings.Contains(key, "@") && call.RoutineID == "" && call.SideID == "" {
		f.GroupID = call.GroupID
	} else {
		f.BotID = bot.ID
	}
	return f
}

var (
	yes = true
	no  = false
)

func readOnly() tools.Annotations { return tools.Annotations{ReadOnlyHint: &yes, DestructiveHint: &no} }
func writes() tools.Annotations   { return tools.Annotations{ReadOnlyHint: &no, DestructiveHint: &no} }
func destructive() tools.Annotations {
	return tools.Annotations{ReadOnlyHint: &no, DestructiveHint: &yes}
}

// obj builds a JSON schema object.
func obj(props map[string]any, required ...string) json.RawMessage {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return domain.MustJSON(s)
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": vals}
}

func parse[T any](call tools.Call) (T, error) {
	var v T
	if len(call.Args) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(call.Args, &v); err != nil {
		return v, fmt.Errorf("the arguments are not valid: %v", err)
	}
	return v, nil
}

func jsonResult(v any) tools.Result {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return tools.Error(err.Error())
	}
	return tools.Text(string(b))
}

// handler wraps a typed handler: argument errors and returned errors become
// tool errors the model can read.
func handler[T any](fn func(ctx context.Context, call tools.Call, args T) (tools.Result, error)) func(context.Context, tools.Call) (tools.Result, error) {
	return func(ctx context.Context, call tools.Call) (tools.Result, error) {
		args, err := parse[T](call)
		if err != nil {
			return tools.Error(err.Error()), nil
		}
		res, err := fn(ctx, call, args)
		if err != nil {
			return tools.Error(friendly(err)), nil
		}
		return res, nil
	}
}

func friendly(err error) string {
	if errors.Is(err, store.ErrNotFound) {
		return "Not found. Check the id or name."
	}
	return err.Error()
}

// changesFunc says what a call would change, before and after.
type changesFunc func(ctx context.Context, call tools.Call) []domain.ApprovalChange

// gated adds an approval check in front of a tool.
func (p *Provider) gated(t tools.Tool, preview func(json.RawMessage) string, changes ...changesFunc) tools.Tool {
	inner := t.Handler
	t.InputSchema = withReason(t.InputSchema)
	t.Handler = func(ctx context.Context, call tools.Call) (tools.Result, error) {
		var reason string
		call.Args, reason = takeReason(call.Args)
		if p.Approvals != nil {
			turn := call.TurnID
			if turn == "" && p.Messenger != nil {
				turn = p.Messenger.CurrentTurn(p.sessionKey(ctx, call))
			}
			req := approvals.Request{BotID: call.BotID, TurnID: turn, Kind: t.Kind, Server: "acorn", Tool: t.Name,
				Title: titleFor(t, call.Args), Input: call.Args, ReadOnly: t.Annotations.ReadOnlyHint,
				Destructive: t.Annotations.DestructiveHint, Reason: reason}
			for _, f := range changes {
				req.Changes = f(ctx, call)
			}
			if preview != nil {
				req.Preview = preview(call.Args)
			}
			d := p.Approvals.Check(ctx, req)
			if !d.Allowed {
				msg := "The user did not allow this action."
				switch d.Outcome {
				case approvals.OutcomeExpired:
					msg = "Nobody answered the approval request in time, so the action was not done."
				case approvals.OutcomeRule, approvals.OutcomePreset:
					msg = "This action is blocked by an approval rule."
				}
				if t := d.DenialText(); t != "" {
					msg = t
				} else if d.Answer != "" {
					msg += " Note from the user: " + d.Answer
				}
				return tools.Error(msg), nil
			}
		}
		return inner(ctx, call)
	}
	return t
}

func titleFor(t tools.Tool, args json.RawMessage) string {
	title := t.Annotations.Title
	if title == "" {
		title = t.Name
	}
	var m map[string]any
	if json.Unmarshal(args, &m) == nil {
		for _, k := range []string{"command", "text", "target", "name", "bot", "path", "keys"} {
			if v, ok := m[k].(string); ok && v != "" {
				return title + ": " + domain.Truncate(v, 80)
			}
		}
	}
	return title
}

func argString(key string) func(json.RawMessage) string {
	return func(raw json.RawMessage) string {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			if v, ok := m[key].(string); ok {
				return v
			}
		}
		return ""
	}
}

// --- secrets placeholders ---

var placeholder = regexp.MustCompile(`\{\{\s*secret:([A-Za-z0-9_]+)\s*\}\}`)

// ResolvePlaceholders replaces {{secret:NAME}} with values the bot may use.
// It returns the resolved text and the values used (for scrubbing).
func ResolvePlaceholders(ctx context.Context, s *store.Store, bot domain.Bot, text string) (string, []string, error) {
	var used []string
	var firstErr error
	out := placeholder.ReplaceAllStringFunc(text, func(m string) string {
		name := placeholder.FindStringSubmatch(m)[1]
		sec, err := s.Secret(ctx, name)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("there is no secret named %s (secrets_list shows the names)", name)
			}
			return m
		}
		if !domain.SecretAllowed(sec, bot) {
			if firstErr == nil {
				firstErr = fmt.Errorf("you are not allowed to use the secret %s", name)
			}
			return m
		}
		v, err := s.SecretValue(ctx, sec.ID, domain.Now())
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("the secret %s could not be opened", name)
			}
			return m
		}
		used = append(used, v)
		return v
	})
	return out, used, firstErr
}

// BotScrubber cleans text of every secret value the bot may use (and the
// values just used), in raw and encoded forms. Reading values for scrubbing
// does not count as a use.
func BotScrubber(ctx context.Context, s *store.Store, bot domain.Bot, used []string) *vault.Scrubber {
	set := map[string]string{}
	if all, err := s.Secrets(ctx); err == nil {
		for _, sec := range all {
			if !domain.SecretAllowed(sec, bot) {
				continue
			}
			if v, err := s.SecretValue(ctx, sec.ID, time.Time{}); err == nil {
				set[sec.Name] = v
			}
		}
	}
	for i, v := range used {
		set[fmt.Sprintf("used-%d", i)] = v
	}
	return vault.NewScrubber(set)
}

// Scrub replaces secret values in text with [secret].
func Scrub(text string, values []string) string {
	for _, v := range values {
		if len(v) >= 4 {
			text = strings.ReplaceAll(text, v, "[secret]")
		}
	}
	return text
}
