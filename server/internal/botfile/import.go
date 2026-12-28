package botfile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/features"
	"acorn/internal/memory"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/skills"
)

// offer is a file the user looks at. It stays here in between, so that what
// was shown is what gets saved.
type offer struct {
	Import
	contents contents
}

// Import is what a file holds, for the user to look at.
type Import struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Role         string        `json:"role"`
	Instructions string        `json:"instructions"`
	Avatar       domain.Avatar `json:"avatar"`
	// Brain is what the bot ran on; BrainReady says it is set up here too.
	Brain      *domain.Brain `json:"brain"`
	BrainReady bool          `json:"brainReady"`
	// ApprovalPreset is what the bot gets: never looser than balanced.
	ApprovalPreset domain.Preset `json:"approvalPreset"`
	Loosened       bool          `json:"loosened"` // the file asked for a looser one
	// Permissions are what the file asks for. The bot has only what the user turns on.
	Permissions domain.BotPermissions `json:"permissions"`
	Routines    []ImportRoutine       `json:"routines"`
	Connections []Need                `json:"connections"`
	Secrets     []Need                `json:"secrets"`
	Pages       []ImportPage          `json:"pages"`
	// Skills is an open skill import: its files are read with it.
	Skills *skills.Import `json:"skills"`
	// Notes are sentences about what was changed or cannot be used.
	Notes []string `json:"notes"`
	// Source says where the bot comes from.
	Source Source `json:"source"`
	// Memories are what the bot knew where it was. They are saved only when
	// the user says so.
	Memories []string `json:"memories"`
}

// ImportRoutine is a routine of the file. It is saved turned off.
type ImportRoutine struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	When   string `json:"when"`
	// Problem says why it cannot be saved ("" = it can).
	Problem string `json:"problem,omitempty"`

	input domain.RoutineInput
}

// Need is a connection or a secret the bot works with.
type Need struct {
	Name string `json:"name"`
	// ID is the one of this name that is here; nil = there is none yet.
	ID *string `json:"id"`
	// Asked: the file names it. Else it is one that every bot here may use.
	Asked    bool `json:"asked"`
	EveryBot bool `json:"everyBot"`
}

// ImportPage is a page of the file.
type ImportPage struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Format string `json:"format"`
	Size   int    `json:"size"`
}

// Install is what the user said yes to.
type Install struct {
	Name        string                `json:"name"` // "" = as in the file
	Brain       *domain.Brain         `json:"brain"`
	Permissions domain.BotPermissions `json:"permissions"`
	Connections []string              `json:"connections"` // ids
	Secrets     []string              `json:"secrets"`     // ids
	Skills      []string              `json:"skills"`      // names
	Replace     []string              `json:"replace"`     // skills that may replace installed ones
	Routines    bool                  `json:"routines"`
	Pages       bool                  `json:"pages"`
	Memories    bool                  `json:"memories"`
}

// ErrNoImport: the file is not open any more.
var ErrNoImport = errors.New("this import is no longer open")

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Offer reads a file and says what is in it. Nothing is saved. The file is a
// bot file of Acorn, the export of a Hermes agent, or a text with what a bot
// said about itself.
func (s *Service) Offer(ctx context.Context, data []byte) (Import, error) {
	c, err := read(ctx, data)
	if err != nil {
		return Import{}, err
	}
	return s.offer(ctx, c)
}

// offer says what a bot from anywhere holds, and keeps it until the user decides.
func (s *Service) offer(ctx context.Context, c contents) (Import, error) {
	var err error
	in := Import{ID: domain.NewID(), Notes: []string{}, Routines: []ImportRoutine{}, Connections: []Need{}, Secrets: []Need{}, Pages: []ImportPage{},
		ApprovalPreset: domain.PresetBalanced, Source: c.from, Memories: []string{}}
	if in.Source.Kind == "" {
		in.Source.Kind = SourceAcorn
	}
	hidden := false
	text := func(s string) string {
		out, had := visible(s)
		hidden = hidden || had
		return out
	}
	line := func(s string, most int) string {
		return domain.Truncate(strings.Join(strings.Fields(text(s)), " "), most)
	}

	if in.Permissions, err = offerPermissions(c.Bot.Permissions); err != nil {
		return Import{}, invalid("the list of websites in the file is not valid: %v", err)
	}
	in.Name, in.Role, in.Instructions = line(c.Bot.Name, 79), line(c.Bot.Role, 199), text(c.Bot.Instructions)
	if in.Name == "" {
		return Import{}, invalid("the bot in the file has no name")
	}
	in.Source.Author = line(in.Source.Author, 79)
	in.Memories = known(c.memories, func(m string) string { return line(m, memory.MaxContent-1) }, &in.Notes)
	in.Notes = append(in.Notes, c.notes...)
	if in.Source.Kind != SourceAcorn {
		atLocalTime(c.Routines, s.zone(ctx))
		if HoldsSecret(in.Instructions) {
			in.Notes = append(in.Notes, "The instructions hold something that looks like a password or a key. A bot gets such a thing as a secret, not in its instructions: take it out after you added the bot.")
		}
	}
	in.Avatar = domain.Avatar{Seed: c.Bot.Avatar.Seed, Colors: []string{}}
	if slices.Contains(domain.AvatarShapes, c.Bot.Avatar.Shape) {
		in.Avatar.Shape = c.Bot.Avatar.Shape
	}
	if len(c.Bot.Avatar.Colors) <= 5 && !slices.ContainsFunc(c.Bot.Avatar.Colors, func(x string) bool { return !hexColor.MatchString(x) }) {
		in.Avatar.Colors = domain.NonNil(c.Bot.Avatar.Colors)
	}
	if e := c.Bot.Avatar.Emoji; e != "" && len(e) <= 40 && len([]rune(e)) <= 8 {
		in.Avatar.Emoji = &e
	}
	if len(in.Avatar.Colors) == 0 {
		in.Avatar = bots.RandomAvatar()
	}
	if f := c.Bot.Avatar.Figure; f != nil {
		f.Name = line(f.Name, 39)
		if (domain.Avatar{Figure: f}).Check() == nil {
			in.Avatar.Figure = f
		}
	}
	if (domain.Avatar{Picture: c.Bot.Avatar.Picture}).Check() == nil {
		in.Avatar.Picture = c.Bot.Avatar.Picture
	}
	switch c.Bot.Approvals {
	case domain.PresetCareful:
		in.ApprovalPreset = domain.PresetCareful
	case domain.PresetAutonomous:
		in.Loosened = true
	}
	if b := c.Bot.Brain; b != nil && b.Check() == nil {
		in.Brain, in.BrainReady = b, s.deps.CanRun(*b)
	}
	for _, r := range c.Routines {
		o, err := s.offerRoutine(ctx, r, text)
		if err != nil {
			return Import{}, err
		}
		in.Routines = append(in.Routines, o)
	}
	if err := s.offerNeeds(ctx, &in, c, func(n string) string { return line(n, 79) }); err != nil {
		return Import{}, err
	}
	pagesOn := features.On(ctx, s.deps.Store, features.Pages)
	for i, p := range c.Pages {
		if !pagesOn {
			in.Notes = append(in.Notes, "Pages are turned off, so the pages in the file are left out.")
			c.Pages = nil
			break
		}
		c.texts[p.Name] = text(c.texts[p.Name])
		c.Pages[i].Title = line(p.Title, pages.MaxTitle-1)
		if p.Format != domain.PageHTML {
			c.Pages[i].Format = domain.PageMarkdown
		}
		in.Pages = append(in.Pages, ImportPage{Name: p.Name, Title: cmp.Or(c.Pages[i].Title, p.Name), Format: c.Pages[i].Format, Size: len(c.texts[p.Name])})
	}
	if c.found != nil {
		if !features.On(ctx, s.deps.Store, features.Skills) {
			in.Notes = append(in.Notes, "Skills are turned off, so the skills in the file are left out.")
		} else {
			o, err := s.deps.Skills.Hold(*c.found)
			if err != nil {
				return Import{}, err
			}
			in.Skills = &o
			in.Notes = append(in.Notes, hiddenInSkills(c.found.Skills)...)
		}
	}
	if hidden {
		in.Notes = append(in.Notes, "The file had characters that do not show. They were taken out, so what you read here is what the bot gets.")
	}
	s.open.Put(in.ID, &offer{Import: in, contents: c})
	return in, nil
}

// maxMemories is how many things a bot brings along at most.
const maxMemories = 200

// known cleans what a bot knew: one line each, none twice, and nothing that
// looks like a password or a key.
func known(all []string, line func(string) string, notes *[]string) []string {
	out, secrets, over := []string{}, 0, 0
	for _, m := range all {
		m = line(m)
		switch {
		case m == "" || slices.Contains(out, m):
		case HoldsSecret(m):
			secrets++
		case len(out) == maxMemories:
			over++
		default:
			out = append(out, m)
		}
	}
	if secrets > 0 {
		*notes = append(*notes, fmt.Sprintf("%s it knew %s like a password or a key, and %s left out.", count(secrets, "thing"), plural(secrets, "looks", "look"), plural(secrets, "is", "are")))
	}
	if over > 0 {
		*notes = append(*notes, fmt.Sprintf("It knew more than Acorn takes at once: the last %s left out.", plural(over, "one is", fmt.Sprint(over, " are"))))
	}
	return out
}

func plural(n int, one, more string) string {
	if n == 1 {
		return one
	}
	return more
}

// count is "1 thing" or "3 things".
func count(n int, what string) string { return fmt.Sprintf("%d %s", n, plural(n, what, what+"s")) }

// hiddenInSkills names files with characters that do not show. They are
// installed as they are, so the user must know.
func hiddenInSkills(list []skills.FoundSkill) (notes []string) {
	for _, sk := range list {
		hiding := slices.DeleteFunc(slices.Clone(sk.Files), func(f skills.File) bool { return !f.Hides() })
		if len(hiding) > 0 {
			notes = append(notes, fmt.Sprintf("The skill $%s has characters that do not show, in %s. Open the file: they are written out there.", sk.Name, someOf(hiding)))
		}
	}
	return notes
}

func offerPermissions(p permissions) (domain.BotPermissions, error) {
	out := domain.BotPermissions{ManageBots: p.ManageBots, UseComputer: p.UseComputer, Shell: p.Shell, Network: p.Network, MessageBots: p.MessageBots, Internet: domain.InternetOff}
	switch {
	case p.Network && p.Sites != nil:
		out.Internet, out.Sites = domain.InternetSites, p.Sites
	case p.Network:
		out.Internet = domain.InternetAll
	}
	return out.Over(domain.BotPermissions{})
}

func (s *Service) offerRoutine(ctx context.Context, r routine, text func(string) string) (ImportRoutine, error) {
	in := domain.RoutineInput{Name: strings.TrimSpace(text(r.Name)), Prompt: text(r.Prompt), Notify: r.Notify, Triggers: []domain.Trigger{},
		RoutineOptions: domain.RoutineOptions{Beside: r.Beside, Missed: r.Missed, MaxRuns: r.MaxRuns, Remember: r.Remember}}
	for _, t := range r.Triggers {
		d := domain.Trigger{Type: t.Type, Schedule: t.Schedule}
		if t.Watch != nil {
			w := t.Watch
			d.Watch = &domain.WatchConfig{EverySeconds: w.EverySeconds, Source: domain.WatchSource{Kind: w.Kind, URL: text(w.URL),
				Selector: text(w.Selector), Contains: text(w.Contains), Command: text(w.Command), Path: text(w.Path)}}
		}
		in.Triggers = append(in.Triggers, d)
	}
	out := ImportRoutine{Name: in.Name, Prompt: in.Prompt, input: in}
	when, err := s.deps.Routines.Check(ctx, in)
	if errors.Is(err, routines.ErrInvalid) {
		out.Problem = strings.TrimPrefix(err.Error(), routines.ErrInvalid.Error()+": ")
	} else if err != nil {
		return out, err
	}
	out.When = strings.TrimSpace(strings.Join(append([]string{when}, inFull(in)...), "\n"))
	return out, nil
}

// inFull says what a routine does beside its prompt. The few words of the
// routines cut an address short, and what runs or is read by itself is not
// hidden.
func inFull(in domain.RoutineInput) (lines []string) {
	add := func(when bool, line string) {
		if when {
			lines = append(lines, line)
		}
	}
	add(len(in.Triggers) == 0, "Runs only when you start it.")
	for _, t := range in.Triggers {
		if t.Watch == nil {
			continue
		}
		w := t.Watch.Source
		add(w.URL != "", "Reads this address: "+w.URL)
		add(w.Selector != "", "Only this part of the page: "+w.Selector)
		add(w.Command != "", "Runs this command: "+w.Command)
		add(w.Path != "", "Reads this file: "+w.Path)
		add(w.Contains != "", "Only lines with: "+w.Contains)
	}
	add(in.Notify == domain.NotifyAlways, "Always notifies you.")
	add(in.Notify == domain.NotifyNever, "Never notifies you.")
	add(in.Missed == domain.MissedSkip, "Skips runs that were missed.")
	add(in.Missed == domain.MissedTell, "Only tells you about runs that were missed.")
	add(in.MaxRuns > 0, fmt.Sprintf("Ends after %d runs.", in.MaxRuns))
	add(in.Beside, "Runs beside the chat.")
	add(!in.Remembers(), "Does not know what earlier runs reported.")
	return lines
}

// offerNeeds matches names of the file with what is here, and adds the
// connections that every bot may use: a new bot would have them at once.
func (s *Service) offerNeeds(ctx context.Context, in *Import, c contents, line func(string) string) error {
	conns, err := s.deps.Store.Connections(ctx)
	if err != nil {
		return err
	}
	secrets, err := s.deps.Store.Secrets(ctx)
	if err != nil {
		return err
	}
	for _, name := range c.Connections {
		n := Need{Name: line(name), Asked: true}
		if i := slices.IndexFunc(conns, func(x domain.Connection) bool { return strings.EqualFold(x.Name, n.Name) }); i >= 0 {
			n.ID, n.EveryBot = &conns[i].ID, conns[i].BotIDs == nil
		}
		in.Connections = append(in.Connections, n)
	}
	for _, x := range conns {
		if x.BotIDs == nil && !slices.ContainsFunc(in.Connections, func(n Need) bool { return n.ID != nil && *n.ID == x.ID }) {
			in.Connections = append(in.Connections, Need{Name: x.Name, ID: &x.ID, EveryBot: true})
		}
	}
	for _, name := range c.Secrets {
		n := Need{Name: line(name), Asked: true}
		if i := slices.IndexFunc(secrets, func(x domain.Secret) bool { return strings.EqualFold(x.Name, n.Name) }); i >= 0 {
			n.ID = &secrets[i].ID
		}
		in.Secrets = append(in.Secrets, n)
	}
	return nil
}

// Forget drops a file that the user does not want.
func (s *Service) Forget(id string) { s.open.Drop(id) }

// PageText is the content of a page of the file, to read before.
func (s *Service) PageText(id, name string) (string, error) {
	o, open := s.open.Get(id)
	if !open {
		return "", ErrNoImport
	}
	if !slices.ContainsFunc(o.Pages, func(p ImportPage) bool { return p.Name == name }) {
		return "", ErrNoImport
	}
	return o.contents.texts[name], nil
}

// Install makes the bot of a file, with what the user turned on and nothing
// else. When a part fails there is no bot, and the file stays open: the user
// can correct what was wrong and try again.
func (s *Service) Install(ctx context.Context, id string, yes Install) (domain.Bot, error) {
	o, open := s.open.Get(id)
	if !open {
		return domain.Bot{}, ErrNoImport
	}
	if err := s.check(ctx, o, yes); err != nil {
		return domain.Bot{}, err
	}
	may := allowed(o.Permissions, yes.Permissions)
	name := cmp.Or(strings.TrimSpace(yes.Name), o.Name)
	in := domain.BotInput{Name: &name, Role: &o.Role, Instructions: &o.Instructions, Avatar: &o.Avatar, Brain: yes.Brain,
		Permissions: &may, ApprovalPreset: &o.ApprovalPreset,
		// An empty list, not nil: nil is every secret.
		SecretIDs: domain.Some([]string{})}
	return s.deps.Bots.CreateWith(ctx, in, func(botID string) error {
		// Bots are made one after the other: a second press waited for the first.
		if _, open := s.open.Get(id); !open {
			return ErrNoImport
		}
		if err := s.fill(ctx, botID, o, yes); err != nil {
			return err
		}
		s.Forget(id)
		return nil
	})
}

// check refuses before anything is written.
func (s *Service) check(ctx context.Context, o *offer, yes Install) error {
	if yes.Brain == nil {
		return invalid("choose a brain for the bot")
	}
	if err := yes.Brain.Check(); err != nil {
		return invalid("%v", err)
	}
	conns, err := s.deps.Store.Connections(ctx)
	if err != nil {
		return err
	}
	for _, id := range yes.Connections {
		if !slices.ContainsFunc(conns, func(x domain.Connection) bool { return x.ID == id }) {
			return invalid("one of the connections is no longer there")
		}
	}
	secrets, err := s.deps.Store.Secrets(ctx)
	if err != nil {
		return err
	}
	for _, id := range yes.Secrets {
		if !slices.ContainsFunc(secrets, func(x domain.Secret) bool { return x.ID == id }) {
			return invalid("one of the secrets is no longer there")
		}
	}
	if len(yes.Skills) == 0 {
		return nil
	}
	if o.Skills == nil {
		return invalid("there are no skills in the file")
	}
	return s.deps.Skills.CanInstall(o.Skills.ID, yes.Skills, yes.Replace)
}

// allowed is what the user said yes to. A client that knows only one switch
// for the internet means what the file asks for.
func allowed(asked, yes domain.BotPermissions) domain.BotPermissions {
	switch {
	case yes.Internet != "":
	case yes.Network && asked.Network:
		yes.Internet, yes.Sites = asked.Internet, asked.Sites
	case yes.Network:
		yes.Internet = domain.InternetAll
	default: // no, also for its commands
		yes.Internet = domain.InternetOff
	}
	return yes
}

// fill gives a new bot what the user turned on. What others have a part in
// comes last: the skills, which stay when a later step fails, and then who may
// use what.
func (s *Service) fill(ctx context.Context, botID string, o *offer, yes Install) error {
	if yes.Pages {
		for _, p := range o.Pages {
			if _, _, err := s.deps.Pages.Write(ctx, pages.WriteInput{BotID: botID, Name: p.Name, Title: p.Title, Format: p.Format, Content: o.contents.texts[p.Name]}); err != nil {
				return err
			}
		}
	}
	if yes.Memories && len(o.Memories) > 0 {
		items := make([]memory.ImportItem, len(o.Memories))
		for i, m := range o.Memories {
			// It had them at hand in every chat where it was.
			items[i] = memory.ImportItem{Text: m, Kind: domain.MemoryCore}
		}
		if _, err := s.deps.Memory.SaveImport(ctx, botID, items); err != nil {
			return err
		}
	}
	if yes.Routines {
		for _, r := range o.Routines {
			if r.Problem != "" {
				continue
			}
			in := r.input
			in.BotID, in.Enabled = botID, false
			if _, err := s.deps.Routines.Create(ctx, in, domain.CreatedByUser); err != nil {
				return err
			}
		}
	}
	if len(yes.Skills) > 0 {
		if _, err := s.deps.Skills.InstallImport(ctx, o.Skills.ID, yes.Skills, yes.Replace); err != nil {
			return err
		}
	}
	return s.deps.Bots.SetBotAccess(ctx, botID, yes.Connections, yes.Secrets)
}
