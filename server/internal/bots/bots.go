// Package bots creates, changes and deletes bots. The API and the Acorn
// tools (bot_create, bot_update, bot_delete) both use it.
package bots

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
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
}

// Groups is what the service needs from the groups.
type Groups interface {
	// BotRemoved takes a deleted bot out of its groups.
	BotRemoved(ctx context.Context, botID string)
	// PutBack gives a restored bot its places in groups again.
	PutBack(ctx context.Context, botID string, places []domain.TrashedMembership)
}

// Routines is what the service needs from the routines.
type Routines interface {
	// BotRestored makes the routines of a restored bot ready to run again.
	BotRestored(ctx context.Context, botID string)
}

// Sites is what the service needs from the websites of the bots.
type Sites interface {
	// Recheck ends the connections a bot may no longer have.
	Recheck(ctx context.Context, botID string)
}

// Service manages bots.
type Service struct {
	// mu is held while a bot is made or changed: a handle and its folder, and
	// the instructions and their version, belong together.
	mu       sync.Mutex
	store    *store.Store
	bus      events.Publisher
	files    *files.Manager
	engine   Engine
	groups   Groups
	routines Routines
	sites    Sites
}

// New returns a service.
func New(s *store.Store, bus events.Publisher, f *files.Manager, e Engine, g Groups, r Routines, w Sites) *Service {
	return &Service{store: s, bus: bus, files: f, engine: e, groups: g, routines: r, sites: w}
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
		Shape: domain.AvatarChoices[rand.IntN(len(domain.AvatarChoices))]}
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

// handleTaken is the reason why a new handle cannot be used; nil when it is free.
// The folder of a handle can outlive its bot, and holds its files and sign-ins.
func (s *Service) handleTaken(ctx context.Context, h string) (taken, err error) {
	_, err = s.store.Bot(ctx, h)
	if err == nil {
		return invalid("the handle @%s is taken", h), nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	_, err = os.Lstat(s.files.BotDir(h))
	if err == nil {
		return invalid("the handle @%s is taken: the files of an earlier bot are still there", h), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return nil, nil
}

// freeHandle returns base, or base-2, base-3 … when it is taken.
func (s *Service) freeHandle(ctx context.Context, base string) (string, error) {
	h := base
	for i := 2; ; i++ {
		taken, err := s.handleTaken(ctx, h)
		if err != nil || taken == nil {
			return h, err
		}
		suffix := fmt.Sprintf("-%d", i)
		h = strings.TrimRight(base[:min(len(base), 32-len(suffix))], "-_") + suffix
	}
}

// newHandle checks a handle that somebody chose. current is the handle of the
// bot now ("" for a new one).
func (s *Service) newHandle(ctx context.Context, chosen, current string) (string, error) {
	h := strings.ToLower(strings.TrimPrefix(chosen, "@"))
	if !files.ValidHandle(h) {
		return "", invalid("a handle uses lowercase letters, digits, - and _ (at most 32)")
	}
	if h == current {
		return h, nil
	}
	taken, err := s.handleTaken(ctx, h)
	return h, cmp.Or(err, taken)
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
	return s.CreateWith(ctx, in, func(string) error { return nil })
}

// CreateWith makes a bot, and fill adds to it before anybody hears of it. When
// a step fails nothing stays of the bot. fill must not call what makes or
// changes a bot: it would wait for itself.
func (s *Service) CreateWith(ctx context.Context, in domain.BotInput, fill func(id string) error) (domain.Bot, error) {
	name := strings.TrimSpace(domain.Deref(in.Name))
	if name == "" {
		return domain.Bot{}, invalid("a bot needs a name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := domain.Now()
	b := domain.Bot{ID: domain.NewID(), ThreadID: domain.NewID(), Permissions: DefaultPermissions(),
		ApprovalPreset: domain.PresetBalanced, ConnectionIDs: []string{}, Avatar: RandomAvatar(), CreatedAt: now, UpdatedAt: now}
	if in.Brain == nil {
		return b, invalid("choose a brain for the bot")
	}
	if err := in.Brain.Check(); err != nil {
		return b, invalid("%v", err)
	}
	b.Brain = *in.Brain
	if err := s.apply(&b, in); err != nil {
		return b, err
	}
	var err error
	if chosen := domain.Deref(in.Handle); chosen != "" {
		b.Handle, err = s.newHandle(ctx, chosen, "")
	} else {
		b.Handle, err = s.freeHandle(ctx, HandleFrom(name))
	}
	if err != nil {
		return b, err
	}
	if err := s.store.CreateBot(ctx, b); err != nil {
		return b, err
	}
	if _, err = s.files.EnsureHome(b.Handle); err != nil {
		err = fmt.Errorf("create the bot's home folder: %w", err)
	}
	if err == nil {
		err = s.store.AddInstructionVersion(ctx, b.ID, b.Instructions, s.author(ctx), nil, now)
	}
	if err == nil {
		err = fill(b.ID)
	}
	if err != nil {
		return b, errors.Join(err, s.discard(context.WithoutCancel(ctx), b))
	}
	return s.announce(ctx, b.ID)
}

// discard removes a bot that was not finished.
func (s *Service) discard(ctx context.Context, b domain.Bot) error {
	if err := s.store.DeleteBot(ctx, b.ID, domain.Now(), domain.BotTrash{}); err != nil {
		return err
	}
	if err := s.store.PurgeBot(ctx, b.ID); err != nil {
		return err
	}
	return os.RemoveAll(s.files.BotDir(b.Handle))
}

// announce tells the apps how a bot is now.
func (s *Service) announce(ctx context.Context, id string) (domain.Bot, error) {
	b, err := s.Get(ctx, id)
	if err == nil {
		s.bus.Publish(events.TypeBotUpdated, b)
	}
	return b, err
}

// apply copies set fields of in onto b, but not the handle, which has a folder,
// and not the brain, which the engine changes.
func (s *Service) apply(b *domain.Bot, in domain.BotInput) error {
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return invalid("a bot needs a name")
		}
		if err := tooLong("name", name, b.Name, maxName); err != nil {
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
		if err := in.Avatar.Check(); err != nil {
			return invalid("%v", err)
		}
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
		p, err := in.Permissions.Over(b.Permissions)
		if err != nil {
			return invalid("%v", err)
		}
		b.Permissions = p
	}
	if in.ApprovalPreset != nil {
		if !in.ApprovalPreset.Valid() {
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
	if in.Limits != nil {
		if p := in.Limits.Problem(); p != "" {
			return invalid("%s", p)
		}
		b.Limits = in.Limits
		if in.Limits.Empty() {
			b.Limits = nil
		}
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
		if err := f.Brain.Check(); err != nil {
			return nil, invalid("%v", err)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return b, err
	}
	// Everything that can be refused is asked before the first change. The
	// engine refuses a brain before it stores it, so it comes last of these.
	draft := b
	if err := s.apply(&draft, in); err != nil {
		return b, err
	}
	handle := b.Handle
	if in.Handle != nil {
		if handle, err = s.newHandle(ctx, *in.Handle, b.Handle); err != nil {
			return b, err
		}
	}
	if in.Brain != nil {
		if err := s.switchBrain(ctx, b.ID, *in.Brain); err != nil {
			return b, err
		}
	}
	if err := s.change(ctx, b, handle, in); err != nil {
		if in.Brain != nil {
			_, _ = s.announce(ctx, b.ID) // the brain is another one all the same
		}
		return b, err
	}
	return s.announce(ctx, b.ID)
}

// AllowSite puts a website on the list of a bot (domain.BotPermissions.WithSite).
// It adds to the permissions as they are in that moment: what the user changes
// at the same time stays.
func (s *Service) AllowSite(ctx context.Context, id, host string) error {
	now := domain.Now()
	err := s.store.UpdateBot(ctx, id, func(b *domain.Bot) (err error) {
		b.Permissions, err = b.Permissions.WithSite(host)
		b.UpdatedAt = now
		return err
	})
	if err != nil {
		return err
	}
	_, err = s.announce(ctx, id)
	return err
}

// change stores what in says about b, and its files follow the handle.
func (s *Service) change(ctx context.Context, b domain.Bot, handle string, in domain.BotInput) error {
	if handle != b.Handle {
		if err := s.files.Rename(b.Handle, handle); err != nil {
			return fmt.Errorf("move the bot's home folder: %w", err)
		}
	}
	now := domain.Now()
	err := s.store.UpdateBot(ctx, b.ID, func(b *domain.Bot) error {
		b.Handle, b.UpdatedAt = handle, now
		return s.apply(b, in)
	})
	if err != nil {
		if handle != b.Handle {
			err = errors.Join(err, s.files.Rename(handle, b.Handle))
		}
		return err
	}
	if in.Permissions != nil {
		// The new permissions are stored, so they count whatever comes next,
		// and also when the caller is gone.
		s.sites.Recheck(context.WithoutCancel(ctx), b.ID)
	}
	if in.Instructions != nil {
		return s.store.AddInstructionVersion(ctx, b.ID, *in.Instructions, s.author(ctx), nil, now)
	}
	return nil
}

// ChangeAccess runs a change of who may use a connection or a secret, and
// tells the apps about the bots whose lists it touched.
func (s *Service) ChangeAccess(ctx context.Context, change func() error) error {
	before, err := s.store.Bots(ctx)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	after, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, b := range after {
		if i := slices.IndexFunc(before, func(o domain.Bot) bool { return o.ID == b.ID }); i >= 0 &&
			(!slices.Equal(before[i].SecretIDs, b.SecretIDs) || !slices.Equal(before[i].ConnectionIDs, b.ConnectionIDs)) {
			s.bus.Publish(events.TypeBotUpdated, b)
		}
	}
	return nil
}

// SwitchBrain changes the brain (POST /api/bots/{id}/brain).
func (s *Service) SwitchBrain(ctx context.Context, id string, brain domain.Brain) (domain.Bot, error) {
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return b, err
	}
	if err := s.switchBrain(ctx, b.ID, brain); err != nil {
		return b, err
	}
	return s.announce(ctx, b.ID)
}

func (s *Service) switchBrain(ctx context.Context, id string, brain domain.Brain) error {
	if err := brain.Check(); err != nil {
		return invalid("%v", err)
	}
	_, err := s.engine.SwitchBrain(ctx, id, brain)
	return err
}
