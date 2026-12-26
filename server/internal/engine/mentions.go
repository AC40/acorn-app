package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/routines"
	"acorn/internal/skills"
)

// Limits of the context Acorn adds to a message.
const (
	maxMentions       = 20
	maxSkillsPerTurn  = 5
	maxMentionCopy    = 20 << 20 // files of other bots copied into the bot's home
	maxSkillListed    = 50
	maxSkillDescInPro = 200
)

// ErrBadMention is returned for a mention the server cannot take.
var ErrBadMention = errors.New("invalid mention")

// cleanMentions checks the mentions of a new message.
func cleanMentions(in []domain.Mention) ([]domain.Mention, error) {
	if len(in) > maxMentions {
		return nil, fmt.Errorf("%w: at most %d mentions per message", ErrBadMention, maxMentions)
	}
	out := make([]domain.Mention, 0, len(in))
	for _, m := range in {
		m.Kind = strings.TrimSpace(m.Kind)
		m.ID = strings.TrimSpace(m.ID)
		m.Label = domain.Truncate(strings.TrimSpace(m.Label), 200)
		switch m.Kind {
		case domain.MentionBot, domain.MentionFile, domain.MentionRoutine, domain.MentionSkill, domain.MentionConnection:
		default:
			return nil, fmt.Errorf("%w: kind must be bot, file, routine, skill or connection", ErrBadMention)
		}
		if m.ID == "" || len(m.ID) > 1024 {
			return nil, fmt.Errorf("%w: every mention needs an id", ErrBadMention)
		}
		out = append(out, m)
	}
	return out, nil
}

// turnContext is what Acorn adds before the text of a message: the skills
// the message invokes ($name or a skill mention) and what its mentions
// refer to. "" when there is nothing.
func (e *Engine) turnContext(ctx context.Context, bot domain.Bot, in *input) string {
	var b strings.Builder
	hasSkills := features.On(ctx, e.Store, features.Skills)
	var names []string
	seen := map[string]bool{}
	addSkill := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if hasSkills && (in.kind == domain.TurnByUser || in.kind == domain.TurnByRoutine || in.kind == domain.TurnByGroup) {
		for _, n := range skills.Tokens(in.text) {
			if _, err := e.Skills.Get(ctx, n); err == nil {
				addSkill(n)
			}
		}
	}
	var lines []string
	for _, m := range in.mentions {
		if m.Kind == domain.MentionSkill {
			if hasSkills {
				if _, err := e.Skills.Get(ctx, m.ID); err == nil {
					addSkill(m.ID)
					continue
				}
			}
			lines = append(lines, notFound(m))
			continue
		}
		lines = append(lines, e.mentionLine(ctx, bot, m))
	}
	for i, n := range names {
		if i == maxSkillsPerTurn {
			fmt.Fprintf(&b, "[More skills were invoked than fit in one message (%s); call skill_read for them.]\n\n", strings.Join(names[i:], ", "))
			break
		}
		s, err := e.Skills.Get(ctx, n)
		if err != nil {
			continue
		}
		who := "The user invoked"
		if in.kind == domain.TurnByRoutine {
			who = "This routine invokes"
		}
		fmt.Fprintf(&b, "[%s the skill %q. Its SKILL.md follows: follow it for this message. Other files of the skill are in its folder.]\n", who, n)
		fmt.Fprintf(&b, "<skill name=%q path=%q>\n%s\n</skill>\n\n", s.Name, s.Path, strings.TrimSpace(s.Content))
	}
	if len(lines) > 0 {
		b.WriteString("[The user mentioned these in the message (added by Acorn):\n")
		for _, l := range lines {
			b.WriteString("- " + l + "\n")
		}
		b.WriteString("]\n\n")
	}
	return b.String()
}

func notFound(m domain.Mention) string {
	label := m.Label
	if label == "" {
		label = m.ID
	}
	return fmt.Sprintf("%s %q: not found (it may have been deleted or renamed); it was left out.", m.Kind, label)
}

// mentionLine describes one mention for the brain.
func (e *Engine) mentionLine(ctx context.Context, bot domain.Bot, m domain.Mention) string {
	switch m.Kind {
	case domain.MentionBot:
		other, err := e.Store.Bot(ctx, strings.TrimPrefix(m.ID, "@"))
		if err != nil {
			return notFound(m)
		}
		if other.ID == bot.ID {
			return fmt.Sprintf("bot @%s (%s): that is you.", other.Handle, other.Name)
		}
		s := fmt.Sprintf("bot @%s (%s)", other.Handle, other.Name)
		if other.Role != "" {
			s += ", role: " + strings.TrimSuffix(other.Role, ".")
		}
		if bot.Permissions.MessageBots || bot.Permissions.ManageBots {
			return s + fmt.Sprintf(". Reach it with bot_message (to: \"@%s\").", other.Handle)
		}
		return s + ". You cannot message other bots (the user has not given you that ability)."
	case domain.MentionFile:
		return e.fileLine(ctx, bot, m)
	case domain.MentionRoutine:
		r, err := e.Store.Routine(ctx, m.ID)
		if err != nil {
			return notFound(m)
		}
		owner := r.BotID
		if ob, err := e.Store.Bot(ctx, r.BotID); err == nil {
			owner = "@" + ob.Handle
			if ob.ID == bot.ID {
				owner += " (you)"
			}
		}
		state := "enabled"
		if !r.Enabled {
			state = "paused"
		}
		return fmt.Sprintf("routine %q (id %s) of bot %s: %s, %s, notify %s. Prompt: %q. Manage it with routine_list / routine_update / routine_run.",
			r.Name, r.ID, owner, routines.Describe(ctx, e.Store, r), state, r.Notify, domain.Truncate(r.Prompt, 600))
	case domain.MentionConnection:
		c, err := e.Store.Connection(ctx, m.ID)
		if err != nil {
			return notFound(m)
		}
		if !domain.ConnectionAttached(c, bot) {
			return fmt.Sprintf("connection %q: it is not given to you, so its tools are not available. The user can add it in your settings.", c.Name)
		}
		return fmt.Sprintf("connection %q: its tools are available to you on the MCP server %q.", c.Name, mcpName(c.Name))
	}
	return notFound(m)
}

// fileLine resolves a file mention ("shared:/path" or "bot:<id>:/path") to
// a path the bot can open. Paths that leave their root are refused.
func (e *Engine) fileLine(ctx context.Context, bot domain.Bot, m domain.Mention) string {
	label := m.Label
	if label == "" {
		label = m.ID
	}
	var root files.Root
	var p string
	switch {
	case strings.HasPrefix(m.ID, "shared:"):
		root, p = e.Files.SharedRoot(), strings.TrimPrefix(m.ID, "shared:")
	case strings.HasPrefix(m.ID, "bot:"):
		id, rest, ok := strings.Cut(strings.TrimPrefix(m.ID, "bot:"), ":")
		if !ok {
			return notFound(m)
		}
		owner, err := e.Store.Bot(ctx, id)
		if err != nil {
			return notFound(m)
		}
		root, p = e.Files.BotRoot(owner.Handle), rest
	default:
		return fmt.Sprintf("file %q: not a file of the shared folder or of a bot; it was left out.", label)
	}
	full, err := root.Resolve(p)
	if err != nil {
		return fmt.Sprintf("file %q: refused, the path leaves its folder.", label)
	}
	fi, err := os.Stat(full)
	if err != nil {
		return notFound(m)
	}
	kind := "file"
	if fi.IsDir() {
		kind = "folder"
	}
	if e.canRead(bot, full) {
		return fmt.Sprintf("%s %q at %s", kind, label, full)
	}
	// Another bot's folder is hidden from this bot: copy a file over.
	if fi.IsDir() || fi.Size() > maxMentionCopy {
		return fmt.Sprintf("%s %q is in another bot's folder, which you cannot open. Ask the user to put it into the shared folder.", kind, label)
	}
	// The other bot can put another file there at any moment: what is copied is
	// the file that the root opens, not what the name stands for by then.
	dst := ""
	f, fi, err := root.Open(p)
	if err == nil {
		if fi.Size() > maxMentionCopy {
			err = errors.New("it is too large")
		} else {
			dst, err = e.putInHome(bot, "mentions", domain.NewID()+"-"+filepath.Base(full), f)
		}
		f.Close()
	}
	if err != nil {
		return fmt.Sprintf("file %q could not be copied for you: %v", label, err)
	}
	return fmt.Sprintf("file %q (from another bot's folder) copied for you to %s", label, dst)
}

// canRead reports whether a real path is in the bot's home or the shared
// folder, which the bot's brain can open.
func (e *Engine) canRead(bot domain.Bot, real string) bool {
	for _, dir := range []string{e.Files.HomeDir(bot.Handle), e.Files.SharedDir()} {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			dir = r
		}
		if rel, err := filepath.Rel(dir, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// skillsSection lists installed skills for the system prompt.
func (e *Engine) skillsSection(ctx context.Context) string {
	if !features.On(ctx, e.Store, features.Skills) {
		return ""
	}
	list, err := e.Skills.List(ctx)
	if err != nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, `
## Skills

Skills are written instructions for particular kinds of tasks. Each one is a folder in the skill library %s with a SKILL.md and sometimes more files (scripts, templates) that you can read but not change. When a task matches a skill, call skill_read with its name and follow what it says before you start. When the user invokes a skill ($name in the message), its SKILL.md comes with the message. skills_list shows the current list; skill_create saves a new skill when the user asks for one.
`, e.Skills.Dir())
	if len(list) == 0 {
		b.WriteString("\nNo skills were installed when this session started.\n")
		return b.String()
	}
	b.WriteString("\nInstalled skills when this session started:\n")
	for i, s := range list {
		if i == maxSkillListed {
			fmt.Fprintf(&b, "- … and %d more (skills_list shows all)\n", len(list)-i)
			break
		}
		fmt.Fprintf(&b, "- %s: %s\n", s.Name, domain.Truncate(strings.ReplaceAll(s.Description, "\n", " "), maxSkillDescInPro))
	}
	return b.String()
}
