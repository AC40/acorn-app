package bots

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
)

// Delete stops a bot and archives its files. It can come back with Restore
// until store.KeepDeleted is over: its thread, routines, rules and memories
// are kept, but nothing lists or runs them.
func (s *Service) Delete(ctx context.Context, id string) error {
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return err
	}
	gs, err := s.store.GroupsOfBot(ctx, b.ID)
	if err != nil {
		return err
	}
	var trash domain.BotTrash
	for _, g := range gs {
		trash.Groups = append(trash.Groups, domain.TrashedMembership{GroupID: g.ID, Index: slices.Index(g.MemberIDs, b.ID), Emptied: len(g.MemberIDs) == 1})
	}
	// Without the lock: this waits for the turns of the bot, and a turn can
	// wait for the lock. It leaves its groups first, so that no round starts a
	// turn of it any more.
	s.groups.BotRemoved(ctx, b.ID)
	s.engine.BotRemoved(ctx, b.ID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, err = s.store.Bot(ctx, b.ID); err != nil { // its handle can have changed
		return err
	}
	now := domain.Now()
	if trash.Archive, err = s.files.ArchiveName(b.Handle, now); err != nil {
		return fmt.Errorf("archive the bot's files: %w", err)
	}
	if err := s.store.DeleteBot(ctx, b.ID, now, trash); err != nil {
		return err
	}
	s.bus.Publish(events.TypeBotDeleted, map[string]string{"id": b.ID})
	if err := s.files.Archive(b.Handle, trash.Archive); err != nil {
		return fmt.Errorf("the bot was deleted, but archiving its files failed: %w", err)
	}
	return nil
}

// Restore brings a deleted bot back with its thread, files, routines, rules,
// memories and places in groups. When its handle was taken meanwhile it
// gets a free one; note says so.
func (s *Service) Restore(ctx context.Context, id string) (out domain.Bot, note string, err error) {
	d, err := s.store.DeletedBot(ctx, id)
	if err != nil {
		return out, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	handle, err := s.freeHandle(ctx, d.Handle)
	if err != nil {
		return out, "", err
	}
	name := d.Trash.Archive
	if name == "" {
		name = s.files.FindArchive(d.Handle, d.DeletedAt)
	}
	moved := false
	if name != "" {
		if moved, err = s.files.Unarchive(name, handle); err != nil {
			return out, "", fmt.Errorf("move the bot's files back: %w", err)
		}
	}
	if err := s.store.RestoreBot(ctx, d.ID, handle, domain.Now()); err != nil {
		if moved {
			_ = s.files.Archive(handle, name) // as it was
		}
		return out, "", err
	}
	if _, err := s.files.EnsureHome(handle); err != nil {
		return out, "", fmt.Errorf("the bot is back, but its home folder could not be made: %w", err)
	}
	var notes []string
	if handle != d.Handle {
		notes = append(notes, fmt.Sprintf("Another bot is called @%s now, so this one is @%s.", d.Handle, handle))
	}
	if !moved {
		notes = append(notes, "Its files were not in the archive any more; it starts with an empty folder.")
	}
	if out, err = s.announce(ctx, d.ID); err != nil {
		return out, "", err
	}
	s.groups.PutBack(ctx, d.ID, d.Trash.Groups)
	s.routines.BotRestored(ctx, d.ID)
	return out, strings.Join(notes, " "), nil
}

// Purge removes a deleted bot for good: its files first, so that nothing is
// left behind untracked when that fails, then everything in the database.
func (s *Service) Purge(ctx context.Context, id string) error {
	d, err := s.store.DeletedBot(ctx, id)
	if err != nil {
		return err
	}
	name := d.Trash.Archive
	if name == "" {
		name = s.files.FindArchive(d.Handle, d.DeletedAt)
	}
	if name != "" {
		if err := s.files.DropArchive(name); err != nil {
			return fmt.Errorf("remove the files of @%s: %w", d.Handle, err)
		}
	}
	uploads, err := s.store.UploadsOfThread(ctx, d.ThreadID)
	if err != nil {
		return err
	}
	if err := s.store.PurgeBot(ctx, d.ID); err != nil {
		return err
	}
	s.DropUploads(ctx, uploads)
	return nil
}

// DropUploads removes the given uploads unless something still uses them.
func (s *Service) DropUploads(ctx context.Context, ids []string) {
	for _, id := range ids {
		if path, err := s.store.DropUnusedUpload(ctx, id); err == nil && path != "" {
			_ = s.files.DropUpload(id)
		}
	}
}

// DuplicateInput says how to copy a bot.
type DuplicateInput struct {
	Name   string `json:"name"`
	Memory bool   `json:"memory"`
}

// Duplicate makes a new bot with the settings of another: look, role,
// instructions, brain, rights, rules, connections and secrets, and its
// memories when asked. The chat, files and routines are not copied: two
// bots doing the same routine would do everything twice.
func (s *Service) Duplicate(ctx context.Context, id string, in DuplicateInput) (domain.Bot, error) {
	src, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return src, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if name, err = s.copyName(ctx, src.Name); err != nil {
			return src, err
		}
	}
	avatar := src.Avatar
	other := RandomAvatar() // same colours, another shape
	for other.Shape == avatar.Shape {
		other = RandomAvatar()
	}
	avatar.Seed, avatar.Shape, avatar.Figure, avatar.Picture = other.Seed, other.Shape, nil, ""
	secrets := domain.Optional[[]string]{Set: true, Null: src.SecretIDs == nil, Value: src.SecretIDs}
	voice := domain.Optional[domain.BotVoice]{Set: src.Voice != nil}
	if src.Voice != nil {
		voice.Value = *src.Voice
	}
	return s.CreateWith(ctx, domain.BotInput{Name: &name, Role: &src.Role, Avatar: &avatar, Instructions: &src.Instructions,
		Brain: &src.Brain, Permissions: &src.Permissions, ApprovalPreset: &src.ApprovalPreset,
		ConnectionIDs: &src.ConnectionIDs, SecretIDs: secrets, Fallback: src.Fallback, Voice: voice, Limits: src.Limits}, func(id string) error {
		if in.Memory {
			if err := s.store.CopyMemories(ctx, src.ID, id); err != nil {
				return err
			}
		}
		return s.store.CopyBotAccess(ctx, src.ID, id, domain.Now())
	})
}

// copyName is "Ada copy", "Ada copy 2" … A long name gets shorter for it.
func (s *Service) copyName(ctx context.Context, name string) (string, error) {
	bs, err := s.store.Bots(ctx)
	if err != nil {
		return "", err
	}
	base, suffix := []rune(name), " copy"
	for i := 2; ; i++ {
		out := strings.TrimSpace(string(base[:min(len(base), maxName-len(suffix))])) + suffix
		if !slices.ContainsFunc(bs, func(b domain.Bot) bool { return strings.EqualFold(b.Name, out) }) {
			return out, nil
		}
		suffix = fmt.Sprintf(" copy %d", i)
	}
}
