package routines

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/andybalholm/cascadia"

	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// MaxTriggers is the most triggers a routine can have.
const MaxTriggers = 10

// Watch intervals.
const (
	MinWatchEvery     = 5 * time.Minute
	DefaultWatchEvery = 10 * time.Minute
)

func watchEvery(w domain.WatchConfig) time.Duration {
	d := time.Duration(w.EverySeconds) * time.Second
	if d < MinWatchEvery {
		return MinWatchEvery
	}
	return d
}

// triggerChanges says what saveTriggers must do besides writing the rows.
type triggerChanges struct {
	newKeys        []string // webhook triggers that need a key
	resetBaselines []string // watches whose source changed
}

// prepareTriggers checks the wanted trigger list against the stored one:
// it keeps ids and state of triggers that stay, makes ids for new ones and
// works out their next times. Callers hold trigMu.
func (s *Service) prepareTriggers(old, in []domain.Trigger, now time.Time) ([]domain.Trigger, triggerChanges, error) {
	var ch triggerChanges
	if len(in) > MaxTriggers {
		return nil, ch, invalid("a routine can have at most %d triggers", MaxTriggers)
	}
	byID := map[string]domain.Trigger{}
	for _, t := range old {
		byID[t.ID] = t
	}
	seen := map[string]bool{}
	out := make([]domain.Trigger, 0, len(in))
	for i, t := range in {
		t.Type = strings.TrimSpace(t.Type)
		if t.Type == "" {
			switch {
			case t.Schedule != nil:
				t.Type = domain.TriggerSchedule
			case t.Watch != nil:
				t.Type = domain.TriggerWatch
			case t.Event != nil:
				t.Type = domain.TriggerEvent
			case t.Webhook != nil:
				t.Type = domain.TriggerWebhook
			}
		}
		prev, known := byID[t.ID]
		if !known || prev.Type != t.Type || seen[t.ID] {
			known = false
			t.ID = domain.NewID()
			t.State = domain.TriggerState{}
			t.CreatedAt = now
		} else {
			t.State = prev.State
			t.CreatedAt = prev.CreatedAt
		}
		seen[t.ID] = true
		t.HumanText = ""
		n := i + 1
		switch t.Type {
		case domain.TriggerSchedule:
			if t.Schedule == nil {
				return nil, ch, invalid("trigger %d: a schedule trigger needs \"schedule\"", n)
			}
			if err := Validate(*t.Schedule); err != nil {
				return nil, ch, invalid("%v", err)
			}
			t.Webhook, t.Watch, t.Event = nil, nil, nil
			t.State.NextRunAt = Next(*t.Schedule, now, t.State.LastFiredAt)
		case domain.TriggerWebhook:
			t.Schedule, t.Watch, t.Event = nil, nil, nil
			t.Webhook = nil
			t.State.NextRunAt = nil
			if !known {
				ch.newKeys = append(ch.newKeys, t.ID)
			}
		case domain.TriggerWatch:
			if t.Watch == nil {
				return nil, ch, invalid("trigger %d: a watch trigger needs \"watch\"", n)
			}
			w := *t.Watch
			if err := normalizeWatch(&w); err != nil {
				return nil, ch, invalid("%v", err)
			}
			t.Watch = &w
			t.Schedule, t.Webhook, t.Event = nil, nil, nil
			if !known || sourceKey(prev.Watch) != sourceKey(&w) {
				// A new source starts with a new baseline.
				t.State = domain.TriggerState{}
				ch.resetBaselines = append(ch.resetBaselines, t.ID)
				t.State.NextRunAt = &now
			} else if prev.Watch != nil && prev.Watch.EverySeconds != w.EverySeconds && t.State.LastCheckAt != nil {
				next := t.State.LastCheckAt.Add(watchEvery(w))
				t.State.NextRunAt = &next
			}
		case domain.TriggerEvent:
			src := s.eventSource()
			if t.Event == nil || src == nil {
				return nil, ch, invalid("trigger %d: an event trigger needs \"event\"", n)
			}
			e := *t.Event
			if err := src.Normalize(context.Background(), &e); err != nil {
				return nil, ch, invalid("%v", err)
			}
			t.Event = &e
			t.Schedule, t.Webhook, t.Watch = nil, nil, nil
			// Another source, or a pause: start from now, not from the past.
			if !known || !appsources.SameSource(prev.Event, &e) || prev.Paused && !t.Paused {
				failed := t.State.PausedReason != nil
				if !failed || !known || !appsources.SameSource(prev.Event, &e) {
					t.State = domain.TriggerState{LastFiredAt: t.State.LastFiredAt}
					ch.resetBaselines = append(ch.resetBaselines, t.ID)
				}
				t.State.NextRunAt = &now
			}
		default:
			return nil, ch, invalid("trigger %d: type must be schedule, webhook, watch or event", n)
		}
		if known && prev.Paused && !t.Paused {
			// Resumed: start over with the counting of failures.
			t.State.PausedReason, t.State.PausedItemID = nil, nil
			t.State.Failures = 0
			t.State.LastError = nil
			if t.Type == domain.TriggerWatch {
				t.State.NextRunAt = &now
			}
		}
		if !t.Paused {
			t.State.PausedReason, t.State.PausedItemID = nil, nil
		}
		out = append(out, t)
	}
	return out, ch, nil
}

func sourceKey(w *domain.WatchConfig) string {
	if w == nil {
		return ""
	}
	b, _ := json.Marshal(w.Source)
	return string(b)
}

// normalizeWatch checks a watch and fills defaults.
func normalizeWatch(w *domain.WatchConfig) error {
	if w.EverySeconds == 0 {
		w.EverySeconds = int64(DefaultWatchEvery / time.Second)
	}
	if time.Duration(w.EverySeconds)*time.Second < MinWatchEvery {
		return fmt.Errorf("a watch checks at most every %d minutes", int(MinWatchEvery/time.Minute))
	}
	src := &w.Source
	src.Kind = strings.TrimSpace(src.Kind)
	src.Contains = strings.TrimSpace(src.Contains)
	keep := domain.WatchSource{Kind: src.Kind, Contains: src.Contains}
	switch src.Kind {
	case domain.WatchURL:
		u, err := url.Parse(strings.TrimSpace(src.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("a watched address must start with http:// or https://")
		}
		keep.URL = u.String()
		keep.Selector = strings.TrimSpace(src.Selector)
		if keep.Selector != "" {
			if _, err := cascadia.ParseGroup(keep.Selector); err != nil {
				return fmt.Errorf("the CSS selector %q is not valid: %v", keep.Selector, err)
			}
		}
	case domain.WatchCommand:
		keep.Command = strings.TrimSpace(src.Command)
		if keep.Command == "" {
			return fmt.Errorf("a command watch needs a command")
		}
		if len(keep.Command) > 4000 {
			return fmt.Errorf("the command is too long")
		}
	case domain.WatchFile:
		p, err := cleanHomePath(src.Path)
		if err != nil {
			return err
		}
		keep.Path = p
	case domain.WatchMCP:
		keep.ConnectionID = strings.TrimSpace(src.ConnectionID)
		keep.Tool = strings.TrimSpace(src.Tool)
		if keep.ConnectionID == "" || keep.Tool == "" {
			return fmt.Errorf("a connection watch needs a connection and a tool")
		}
		if len(src.Arguments) > 0 && string(src.Arguments) != "null" {
			var m map[string]any
			if err := json.Unmarshal(src.Arguments, &m); err != nil {
				return fmt.Errorf("the tool arguments must be a JSON object")
			}
			keep.Arguments = src.Arguments
		}
	default:
		return fmt.Errorf("a watch source kind must be url, command, file or mcp")
	}
	*src = keep
	return nil
}

// cleanHomePath makes a path relative to the bot's home folder. It must not
// leave the folder.
func cleanHomePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "~")
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ".", nil
	}
	c := path.Clean(p)
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("the path must be inside the bot's home folder")
	}
	return c, nil
}

// saveTriggers writes the list and makes keys and baselines as needed.
func (s *Service) saveTriggers(ctx context.Context, routineID string, ts []domain.Trigger, ch triggerChanges, now time.Time) error {
	if err := s.store.SaveRoutineTriggers(ctx, routineID, ts, now); err != nil {
		return err
	}
	for _, id := range ch.newKeys {
		if _, err := s.newKey(ctx, id); err != nil {
			return err
		}
	}
	for _, id := range ch.resetBaselines {
		_ = s.store.SetTriggerBaseline(ctx, id, "")
	}
	return nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func randomToken(n int) string { return base64.RawURLEncoding.EncodeToString(randomBytes(n)) }

func (s *Service) newKey(ctx context.Context, triggerID string) (string, error) {
	key := "acw_" + randomToken(32)
	hint := "••••" + key[len(key)-4:]
	return key, s.store.SetTriggerKey(ctx, triggerID, key, hint)
}

func (s *Service) webhookOf(ctx context.Context, routineID, triggerID string) (domain.Trigger, error) {
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	if err != nil || t.RoutineID != routineID || t.Type != domain.TriggerWebhook && t.Type != domain.TriggerEvent {
		return t, store.ErrNotFound
	}
	return t, nil
}

// WebhookSecrets returns the key and the signing secret ("" when none) of a
// webhook trigger, for the user's devices.
func (s *Service) WebhookSecrets(ctx context.Context, routineID, triggerID string) (key, signing string, err error) {
	if _, err := s.webhookOf(ctx, routineID, triggerID); err != nil {
		return "", "", err
	}
	return s.store.TriggerSecrets(ctx, triggerID)
}

// NewWebhookKey replaces the key of a webhook trigger; the old one stops working.
func (s *Service) NewWebhookKey(ctx context.Context, routineID, triggerID string) (string, error) {
	if _, err := s.webhookOf(ctx, routineID, triggerID); err != nil {
		return "", err
	}
	key, err := s.newKey(ctx, triggerID)
	if err != nil {
		return "", err
	}
	s.publish(ctx, routineID)
	return key, nil
}

// SetWebhookSigningSecret sets the Standard Webhooks signing secret of a
// trigger. An empty secret with generate makes a new one; an empty secret
// without generate removes it. It returns the secret now in use.
func (s *Service) SetWebhookSigningSecret(ctx context.Context, routineID, triggerID, secret string, generate bool) (string, error) {
	if _, err := s.webhookOf(ctx, routineID, triggerID); err != nil {
		return "", err
	}
	secret = strings.TrimSpace(secret)
	if secret == "" && generate {
		secret = "whsec_" + base64.StdEncoding.EncodeToString(randomBytes(24))
	}
	if secret != "" && len(signingKey(secret)) < 16 {
		return "", invalid("the signing secret is too short")
	}
	if err := s.store.SetTriggerSigningSecret(ctx, triggerID, secret); err != nil {
		return "", err
	}
	s.publish(ctx, routineID)
	return secret, nil
}

// --- words ---

// triggerText says in words when a trigger starts the routine.
func (s *Service) triggerText(ctx context.Context, t domain.Trigger) string {
	if src := s.eventSource(); t.Event != nil && src != nil {
		return EventText(*t.Event, src.AccountName(ctx, t.Event.AccountID))
	}
	return TriggerText(t, s.connName(ctx))
}

func (s *Service) sourceLabel(ctx context.Context, src domain.WatchSource) string {
	return SourceLabel(src, s.connName(ctx))
}

func (s *Service) connName(ctx context.Context) func(string) string {
	return func(id string) string {
		if c, err := s.store.Connection(ctx, id); err == nil {
			return c.Name
		}
		return id
	}
}

// Check validates a routine without making it and says in words when it
// would run (for the suggestions of bots).
func (s *Service) Check(ctx context.Context, in domain.RoutineInput) (string, error) {
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Prompt) == "" {
		return "", invalid("a routine needs a name and a prompt")
	}
	if in.Notify != "" && !validNotify(in.Notify) {
		return "", invalid("notify must be always, on_findings or never")
	}
	now := s.now()
	if err := s.checkOptions(&in.RoutineOptions, in.Enabled, now); err != nil {
		return "", err
	}
	ts, _, err := s.prepareTriggers(nil, in.Triggers, now)
	if err != nil {
		return "", err
	}
	words := make([]string, 0, len(ts))
	for _, t := range ts {
		words = append(words, s.triggerText(ctx, t))
	}
	return strings.Join(words, " · "), nil
}

// Describe says in words when a routine runs, from its stored triggers
// ("Weekdays at 08:00 · Webhook").
func Describe(ctx context.Context, st *store.Store, r domain.Routine) string {
	ts, err := st.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return ""
	}
	if len(ts) == 0 && r.Schedule.Type != "" {
		// A routine row written without its triggers (older code, tests).
		return Human(r.Schedule)
	}
	names := func(id string) string {
		if c, err := st.Connection(ctx, id); err == nil {
			return c.Name
		}
		return id
	}
	var words []string
	for _, t := range ts {
		w := TriggerText(t, names)
		if t.Paused {
			w += " (paused)"
		}
		words = append(words, w)
	}
	if len(words) == 0 {
		return "only when run by hand"
	}
	return strings.Join(words, " · ")
}

// TriggerText says in words when a trigger starts a routine. connName
// turns a connection id into its name.
func TriggerText(t domain.Trigger, connName func(string) string) string {
	switch t.Type {
	case domain.TriggerSchedule:
		if t.Schedule != nil {
			return Human(*t.Schedule)
		}
	case domain.TriggerWebhook:
		return "Webhook"
	case domain.TriggerEvent:
		if t.Event != nil {
			return EventText(*t.Event, "")
		}
	case domain.TriggerWatch:
		if t.Watch != nil {
			return "When " + SourceLabel(t.Watch.Source, connName) + " changes"
		}
	}
	return ""
}

// SourceLabel names a watched source in a few words.
func SourceLabel(src domain.WatchSource, connName func(string) string) string {
	switch src.Kind {
	case domain.WatchURL:
		if u, err := url.Parse(src.URL); err == nil && u.Host != "" {
			host := strings.TrimPrefix(u.Hostname(), "www.")
			if p := strings.Trim(u.Path, "/"); p != "" {
				return domain.Truncate(host+"/"+p, 40)
			}
			return host
		}
		return domain.Truncate(src.URL, 40)
	case domain.WatchCommand:
		return "the output of “" + domain.Truncate(src.Command, 30) + "”"
	case domain.WatchFile:
		if src.Path == "." {
			return "the home folder"
		}
		return src.Path
	case domain.WatchMCP:
		name := src.ConnectionID
		if connName != nil {
			name = connName(src.ConnectionID)
		}
		return src.Tool + " on " + name
	}
	return "the source"
}
