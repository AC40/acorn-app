// Package bots creates, changes and deletes bots. The API and the Acorn
// tools (bot_create, bot_update, bot_delete) both use it.
package bots

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/store"

	"github.com/mozillazg/go-unidecode"
	"golang.org/x/text/unicode/norm"
)

// Engine is what the service needs from the engine.
type Engine interface {
	SwitchBrain(ctx context.Context, botID string, brain domain.Brain) (domain.Bot, error)
	BotRemoved(ctx context.Context, botID string)
	Decorate(bots ...*domain.Bot)
	CanRun(b domain.Brain) bool
	// PutBackInGroups gives a restored bot its places in groups again.
	PutBackInGroups(ctx context.Context, botID string, places []domain.TrashedMembership)
}

// Routines is what the service needs from the routines.
type Routines interface {
	// BotRestored makes the routines of a restored bot ready to run again.
	BotRestored(ctx context.Context, botID string)
}

// Service manages bots.
type Service struct {
	createMu sync.Mutex // two new bots must not pick the same handle
	instrMu  sync.Mutex // a change of instructions and its version stay together
	store    *store.Store
	bus      events.Publisher
	files    *files.Manager
	engine   Engine

	// Routines is set by the app (nil in tests without routines).
	Routines Routines
}

// New returns a service.
func New(s *store.Store, bus events.Publisher, f *files.Manager, e Engine) *Service {
	return &Service{store: s, bus: bus, files: f, engine: e}
}

// ErrInvalid wraps validation errors; the text is for people.
var ErrInvalid = errors.New("invalid bot")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// DefaultPermissions are given to new bots.
func DefaultPermissions() domain.BotPermissions {
	return domain.BotPermissions{Shell: true, Network: true, MessageBots: true}
}

// Palettes for generated avatars.
var palettes = [][]string{
	{"#F6A66B", "#E0603F", "#FFD38A"}, // ember
	{"#8BC98A", "#3F8F6B", "#D8EFA0"}, // moss
	{"#8FB8F2", "#5168D8", "#C7A6FF"}, // dusk
	{"#F7A8C8", "#C2549B", "#FFD0A8"}, // blossom
	{"#F4D06F", "#E39B2D", "#FFF1B8"}, // honey
	{"#86D7D0", "#2F8E9E", "#C6F0B8"}, // lagoon
	{"#B9A6F5", "#6C4FC4", "#F5B8E1"}, // lilac
	{"#F4838A", "#C93A52", "#FFC2BC"}, // cherry
	{"#7CC4EE", "#2F82C4", "#CDEBFA"}, // sky
}

// RandomAvatar returns a random color theme and shape.
func RandomAvatar() domain.Avatar {
	p := palettes[rand.IntN(len(palettes))]
	return domain.Avatar{Colors: append([]string(nil), p...), Seed: rand.Int64N(1 << 31),
		Shape: domain.AvatarShapes[rand.IntN(len(domain.AvatarShapes))]}
}

var notHandle = regexp.MustCompile(`[^a-z0-9_-]+`)

// HandleFrom makes a handle from a name ("Ada Lovelace" -> "ada-lovelace").
// Names in other scripts are written in Latin letters ("Нина" -> "nina"), so
// that a handle can be typed on every keyboard.
func HandleFrom(name string) string {
	latin := unidecode.Unidecode(norm.NFC.String(name))
	latin = strings.NewReplacer("'", "", "`", "", "\"", "").Replace(latin)
	h := strings.Trim(notHandle.ReplaceAllString(strings.ToLower(strings.TrimSpace(latin)), "-"), "-_")
	if len(h) > 24 {
		h = strings.Trim(h[:24], "-_")
	}
	if h == "" {
		h = "bot"
	}
	return h
}

func (s *Service) uniqueHandle(ctx context.Context, base string) string {
	h := base
	for i := 2; ; i++ {
		if _, err := s.store.Bot(ctx, h); errors.Is(err, store.ErrNotFound) {
			return h
		}
		h = fmt.Sprintf("%s-%d", base, i)
	}
}

func validPreset(p string) bool {
	return p == domain.PresetAutonomous || p == domain.PresetBalanced || p == domain.PresetCareful
}

// ValidBrain checks the fields of a brain choice.
func ValidBrain(b domain.Brain) error {
	switch b.Kind {
	case "acp":
		if b.AgentID == "" {
			return invalid("an ACP brain needs an agentId")
		}
	case "api":
		if b.Provider == "" {
			return invalid("an API brain needs a provider")
		}
	default:
		return invalid("brain kind must be acp or api")
	}
	return nil
}

// The most characters of a bot's texts. What was saved before stays as it is
// until it is changed.
const (
	maxName         = 80
	maxRole         = 200
	maxInstructions = 50_000
)

func tooLong(what, now, old string, most int) error {
	if now == old || utf8.RuneCountInString(now) <= most {
		return nil
	}
	return invalid("the %s is longer than %d characters", what, most)
}

// Create makes a bot with its thread and home folder.
func (s *Service) Create(ctx context.Context, in domain.BotInput) (domain.Bot, error) {
	name := strings.TrimSpace(domain.Deref(in.Name))
	if name == "" {
		return domain.Bot{}, invalid("a bot needs a name")
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	now := domain.Now()
	b := domain.Bot{ID: domain.NewID(), Name: name, ThreadID: domain.NewID(), Permissions: DefaultPermissions(),
		ApprovalPreset: domain.PresetBalanced, ConnectionIDs: []string{}, Avatar: RandomAvatar(), CreatedAt: now, UpdatedAt: now}
	if in.Handle != nil && *in.Handle != "" {
		h := strings.ToLower(strings.TrimPrefix(*in.Handle, "@"))
		if !files.ValidHandle(h) {
			return b, invalid("a handle uses lowercase letters, digits, - and _ (at most 32)")
		}
		if _, err := s.store.Bot(ctx, h); err == nil {
			return b, invalid("the handle @%s is taken", h)
		}
		b.Handle = h
	} else {
		b.Handle = s.uniqueHandle(ctx, HandleFrom(name))
	}
	if err := s.apply(&b, in, true); err != nil {
		return b, err
	}
	if _, err := s.files.EnsureHome(b.Handle); err != nil {
		return b, fmt.Errorf("create the bot's home folder: %w", err)
	}
	if err := s.store.CreateBot(ctx, b); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return b, invalid("the handle @%s is taken", b.Handle)
		}
		return b, err
	}
	if err := s.store.AddInstructionVersion(ctx, b.ID, b.Instructions, s.author(ctx), nil, now); err != nil {
		return b, err
	}
	out, err := s.Get(ctx, b.ID)
	if err == nil {
		s.bus.Publish(events.TypeBotUpdated, out)
	}
	return out, err
}

// apply copies set fields of in onto b (brain only when creating; brain
// changes on existing bots go through the engine).
func (s *Service) apply(b *domain.Bot, in domain.BotInput, creating bool) error {
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" {
			return invalid("a bot needs a name")
		}
		name := strings.TrimSpace(*in.Name)
		old := b.Name
		if creating {
			old = ""
		}
		if err := tooLong("name", name, old, maxName); err != nil {
			return err
		}
		b.Name = name
	}
	if in.Role != nil {
		role := strings.TrimSpace(*in.Role)
		if err := tooLong("role", role, b.Role, maxRole); err != nil {
			return err
		}
		b.Role = role
	}
	if in.Avatar != nil {
		b.Avatar = *in.Avatar
		b.Avatar.Colors = domain.NonNil(b.Avatar.Colors)
	}
	if in.Instructions != nil {
		if err := tooLong("text of the instructions", *in.Instructions, b.Instructions, maxInstructions); err != nil {
			return err
		}
		b.Instructions = *in.Instructions
	}
	if in.Permissions != nil {
		b.Permissions = *in.Permissions
	}
	if in.ApprovalPreset != nil {
		if !validPreset(*in.ApprovalPreset) {
			return invalid("approvalPreset must be autonomous, balanced or careful")
		}
		b.ApprovalPreset = *in.ApprovalPreset
	}
	if in.ConnectionIDs != nil {
		b.ConnectionIDs = domain.NonNil(*in.ConnectionIDs)
	}
	if in.Fallback != nil {
		f, err := s.fallback(*in.Fallback)
		if err != nil {
			return err
		}
		b.Fallback = f
	}
	if in.SecretIDs.Set {
		if in.SecretIDs.Null {
			b.SecretIDs = nil
		} else {
			b.SecretIDs = domain.NonNil(in.SecretIDs.Value)
		}
	}
	if in.Voice.Set {
		if err := applyVoice(b, in.Voice); err != nil {
			return err
		}
	}
	if creating {
		if in.Brain == nil {
			return invalid("choose a brain for the bot")
		}
		if err := ValidBrain(*in.Brain); err != nil {
			return err
		}
		b.Brain = *in.Brain
	}
	return nil
}

// fallback checks the fallback brain of a bot; nil = the server's default.
func (s *Service) fallback(f domain.Fallback) (*domain.Fallback, error) {
	switch f.Mode {
	case "", domain.FallbackDefault:
		return nil, nil
	case domain.FallbackOff:
		return &domain.Fallback{Mode: domain.FallbackOff}, nil
	case domain.FallbackOwn:
		if f.Brain == nil {
			return nil, invalid("choose a fallback brain")
		}
		if err := ValidBrain(*f.Brain); err != nil {
			return nil, err
		}
		if !s.engine.CanRun(*f.Brain) {
			return nil, invalid("no installed brain can run that fallback")
		}
		return &f, nil
	}
	return nil, invalid("the fallback mode must be default, off or own")
}

// Get returns a bot with its live status.
func (s *Service) Get(ctx context.Context, idOrHandle string) (domain.Bot, error) {
	b, err := s.store.Bot(ctx, strings.TrimPrefix(idOrHandle, "@"))
	if err != nil {
		return b, err
	}
	s.engine.Decorate(&b)
	return b, nil
}

// List returns all bots with live status.
func (s *Service) List(ctx context.Context) ([]domain.Bot, error) {
	bs, err := s.store.Bots(ctx)
	if err != nil {
		return nil, err
	}
	for i := range bs {
		s.engine.Decorate(&bs[i])
	}
	return bs, nil
}

// Update applies a partial change. A changed brain is switched through the
// engine (handoff); a changed handle moves the home folder.
func (s *Service) Update(ctx context.Context, id string, in domain.BotInput) (domain.Bot, error) {
	if in.Instructions != nil {
		s.instrMu.Lock()
		defer s.instrMu.Unlock()
	}
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return b, err
	}
	if err := s.apply(&b, in, false); err != nil {
		return b, err
	}
	if in.Handle != nil && *in.Handle != b.Handle {
		h := strings.ToLower(strings.TrimPrefix(*in.Handle, "@"))
		if !files.ValidHandle(h) {
			return b, invalid("a handle uses lowercase letters, digits, - and _ (at most 32)")
		}
		if other, err := s.store.Bot(ctx, h); err == nil && other.ID != b.ID {
			return b, invalid("the handle @%s is taken", h)
		}
		if err := s.files.Rename(b.Handle, h); err != nil {
			return b, fmt.Errorf("move the bot's home folder: %w", err)
		}
		b.Handle = h
	}
	b.UpdatedAt = domain.Now()
	if err := s.store.UpdateBot(ctx, b); err != nil {
		return b, err
	}
	if in.Instructions != nil {
		if err := s.store.AddInstructionVersion(ctx, b.ID, b.Instructions, s.author(ctx), nil, b.UpdatedAt); err != nil {
			return b, err
		}
	}
	if in.Brain != nil {
		if err := ValidBrain(*in.Brain); err != nil {
			return b, err
		}
		if _, err := s.engine.SwitchBrain(ctx, b.ID, *in.Brain); err != nil {
			return b, err
		}
	}
	out, err := s.Get(ctx, b.ID)
	if err == nil {
		s.bus.Publish(events.TypeBotUpdated, out)
	}
	return out, err
}

// SwitchBrain changes the brain (POST /api/bots/{id}/brain).
func (s *Service) SwitchBrain(ctx context.Context, id string, brain domain.Brain) (domain.Bot, error) {
	if err := ValidBrain(brain); err != nil {
		return domain.Bot{}, err
	}
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return b, err
	}
	if _, err := s.engine.SwitchBrain(ctx, b.ID, brain); err != nil {
		return b, err
	}
	out, err := s.Get(ctx, b.ID)
	if err == nil {
		s.bus.Publish(events.TypeBotUpdated, out)
	}
	return out, err
}
