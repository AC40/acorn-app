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
	resetBaselines []string // triggers that start again from what they see now
}

// prepareTriggers checks the wanted trigger list against the stored one:
// it keeps ids and state of triggers that stay, makes ids for new ones and
// works out their next times. cameOn is true when the routine is turned on
// again: what happened meanwhile is the past. Callers hold trigMu.
func (s *Service) prepareTriggers(ctx context.Context, old, in []domain.Trigger, cameOn bool, now time.Time) ([]domain.Trigger, triggerChanges, error) {
	var ch triggerChanges
	if len(in) > MaxTriggers {
		return nil, ch, invalid("a routine can have at most %d triggers", MaxTriggers)
	}
	left := map[string]*domain.Trigger{}
	for i := range old {
		left[old[i].ID] = &old[i]
	}
	out := make([]domain.Trigger, 0, len(in))
	for i, w := range in {
		t := domain.Trigger{ID: w.ID, Type: typeOf(w), Paused: w.Paused, CreatedAt: now}
		prev := left[t.ID]
		if prev != nil && prev.Type == t.Type {
			t.State, t.CreatedAt = prev.State, prev.CreatedAt
			delete(left, t.ID) // a second one with this id is a new one
		} else {
			prev, t.ID = nil, domain.NewID()
		}
		resumed := prev != nil && prev.Paused && !t.Paused
		var err error
		reset := false
		switch {
		case t.Type == domain.TriggerSchedule && w.Schedule != nil:
			t.Schedule = w.Schedule
			err = prepareSchedule(&t, prev, resumed || cameOn, now)
		case t.Type == domain.TriggerWebhook:
			if prev == nil {
				ch.newKeys = append(ch.newKeys, t.ID)
			}
		case t.Type == domain.TriggerWatch && w.Watch != nil:
			t.Watch = domain.Ptr(*w.Watch)
			reset, err = prepareWatch(&t, prev, now)
		case t.Type == domain.TriggerEvent && w.Event != nil:
			t.Event = domain.Ptr(*w.Event)
			reset, err = s.prepareEvent(ctx, &t, prev, cameOn, now)
		case t.Type == domain.TriggerSchedule || t.Type == domain.TriggerWatch || t.Type == domain.TriggerEvent:
			err = fmt.Errorf("trigger %d: a trigger of type %s needs %q", i+1, t.Type, t.Type)
		default:
			err = fmt.Errorf("trigger %d: type must be schedule, webhook, watch or event", i+1)
		}
		if err != nil {
			return nil, ch, invalid("%v", err)
		}
		if reset {
			startOver(&t, now)
			ch.resetBaselines = append(ch.resetBaselines, t.ID)
		}
		if resumed {
			// The counting of failures starts again, and the next look is now.
			t.State.Failures, t.State.LastError = 0, nil
			if t.Watch != nil || t.Event != nil {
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

// typeOf is the type of a trigger; a bot may leave it out.
func typeOf(t domain.Trigger) domain.TriggerType {
	if given := strings.TrimSpace(string(t.Type)); given != "" {
		return domain.TriggerType(given)
	}
	switch {
	case t.Schedule != nil:
		return domain.TriggerSchedule
	case t.Watch != nil:
		return domain.TriggerWatch
	case t.Event != nil:
		return domain.TriggerEvent
	case t.Webhook != nil:
		return domain.TriggerWebhook
	}
	return ""
}

// startOver makes a watch or an event trigger look now and count nothing that
// happened before. Its baseline must be emptied with it.
func startOver(t *domain.Trigger, now time.Time) {
	t.State = domain.TriggerState{LastFiredAt: t.State.LastFiredAt, PausedReason: t.State.PausedReason, PausedItemID: t.State.PausedItemID, NextRunAt: &now}
}

// prepareSchedule works out when a schedule runs next. A run that is due stays
// due, unless the schedule rested: then its missed runs are the past.
func prepareSchedule(t, prev *domain.Trigger, rested bool, now time.Time) error {
	if err := Validate(*t.Schedule); err != nil {
		return err
	}
	same := prev != nil && sameSchedule(*prev.Schedule, *t.Schedule)
	if same && !rested && t.State.NextRunAt != nil {
		return nil
	}
	t.State.NextRunAt = Next(*t.Schedule, now, t.State.LastFiredAt)
	if once := t.Schedule.Type == domain.ScheduleOnce; once && !same && t.State.NextRunAt == nil && t.State.LastFiredAt == nil {
		t.State.NextRunAt = &now // "now" is a moment ago when it gets here
	}
	return nil
}

// sameSchedule compares schedules; a client may send a time without its
// fraction of a second.
func sameSchedule(a, b domain.Schedule) bool {
	if a.At != nil && b.At != nil && a.At.Truncate(time.Second).Equal(b.At.Truncate(time.Second)) {
		a.At = b.At
	}
	return a == b
}

func prepareWatch(t, prev *domain.Trigger, now time.Time) (reset bool, err error) {
	if err := normalizeWatch(t.Watch); err != nil {
		return false, err
	}
	if prev == nil || sourceKey(prev.Watch) != sourceKey(t.Watch) {
		return true, nil
	}
	if last := t.State.LastCheckAt; last != nil && prev.Watch.EverySeconds != t.Watch.EverySeconds {
		t.State.NextRunAt = domain.Ptr(last.Add(watchEvery(*t.Watch)))
	}
	return false, nil
}

// prepareEvent: another source, or a rest that the user wanted, starts from
// now and not from the past. After a pause by the server the events of
// that time are still wanted.
func (s *Service) prepareEvent(ctx context.Context, t, prev *domain.Trigger, cameOn bool, now time.Time) (reset bool, err error) {
	if err := s.apps.Normalize(ctx, t.Event); err != nil {
		return false, err
	}
	if prev == nil || !appsources.SameSource(prev.Event, t.Event) {
		return true, nil
	}
	return !t.Paused && (cameOn || prev.Paused && prev.State.PausedReason == nil), nil
}

func sourceKey(w *domain.WatchConfig) string { return string(domain.MustJSON(w.Source)) }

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
		if err := s.store.SetTriggerBaseline(ctx, id, ""); err != nil {
			return err
		}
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
	if t.Event != nil {
		return EventText(*t.Event, s.apps.AccountName(ctx, t.Event.AccountID))
	}
	return TriggerText(t, connNames(ctx, s.store))
}

func (s *Service) sourceLabel(ctx context.Context, src domain.WatchSource) string {
	return SourceLabel(src, connNames(ctx, s.store))
}

// connNames turns the id of a connection into its name.
func connNames(ctx context.Context, st *store.Store) func(string) string {
	return func(id string) string {
		if c, err := st.Connection(ctx, id); err == nil {
			return c.Name
		}
		return id
	}
}

// Describe says in words when a routine runs, from its stored triggers
// ("Weekdays at 08:00 · Webhook").
func Describe(ctx context.Context, st *store.Store, r domain.Routine) string {
	ts, err := st.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return ""
	}
	if len(ts) == 0 {
		return "only when run by hand"
	}
	words := make([]string, len(ts))
	for i, t := range ts {
		words[i] = TriggerText(t, connNames(ctx, st))
		if t.Paused {
			words[i] += " (paused)"
		}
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
