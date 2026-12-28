package botfile

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/bots"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/features"
	"acorn/internal/memory"
	"acorn/internal/offers"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/secrets"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/vault"
)

// Deps are what the service works with.
type Deps struct {
	Store    *store.Store
	Bots     *bots.Service
	Routines *routines.Service
	Pages    *pages.Service
	Skills   *skills.Library
	Memory   *memory.Service
	// Web reads a bot from an address. It must reach only the public internet.
	Web *http.Client
	// CanRun says whether a brain is set up here.
	CanRun func(domain.Brain) bool
}

// Service writes and reads bot files.
type Service struct {
	deps Deps
	open *offers.Shelf[*offer]
}

// New returns the service.
func New(d Deps) *Service {
	deps.Check("botfile", d)
	return &Service{deps: d, open: offers.New(func(o *offer) {
		if o.Skills != nil {
			d.Skills.Release(o.Skills.ID)
		}
	})}
}

// Share is what a file of a bot would hold, for the user to check and choose.
type Share struct {
	Name     string         `json:"name"`
	FileName string         `json:"fileName"`
	Routines []ShareRoutine `json:"routines"`
	Skills   []ShareSkill   `json:"skills"`
	Pages    []SharePage    `json:"pages"`
	// Connections and Secrets are names; the values stay here.
	Connections []string `json:"connections"`
	Secrets     []string `json:"secrets"`
	// LeftOut says in sentences what cannot go along.
	LeftOut  []string  `json:"leftOut"`
	Findings []Finding `json:"findings"`
}

// ShareRoutine is a routine of the bot.
type ShareRoutine struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	When string `json:"when"`
}

// ShareSkill is a skill of the library.
type ShareSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Files       int    `json:"files"`
	Programs    int    `json:"programs"`
	// Used: a text of the bot names it.
	Used bool `json:"used"`
}

// SharePage is a page of the bot.
type SharePage struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Format string `json:"format"`
}

// Finding is something private in a text.
type Finding struct {
	// Part is "bot", "routine:<id>", "page:<id>" or "skill:<name>".
	Part  string `json:"part"`
	Where string `json:"where"` // for people: "Instructions"
	Kind  string `json:"kind"`  // secret | mail | phone | address | server
	Text  string `json:"text"`  // what was found; of a secret only the start
}

// Choice is what the user wants in the file.
type Choice struct {
	// Routines are ids; nil = all.
	Routines *[]string `json:"routines"`
	Skills   []string  `json:"skills"`
	Pages    []string  `json:"pages"`
	// KeepPrivate leaves what was found in the texts. The values of stored
	// secrets are taken out all the same.
	KeepPrivate bool `json:"keepPrivate"`
}

// gathered is everything that could go into a file, but the skills.
type gathered struct {
	bot         domain.Bot
	routines    []domain.Routine
	pages       []domain.Page
	connections []string
	secrets     []string
	leftOut     []string
}

func (s *Service) gather(ctx context.Context, botID string) (g gathered, err error) {
	if g.bot, err = s.deps.Store.Bot(ctx, botID); err != nil {
		return g, err
	}
	if g.routines, err = s.deps.Routines.List(ctx, g.bot.ID); err != nil {
		return g, err
	}
	if features.On(ctx, s.deps.Store, features.Pages) {
		if g.pages, err = s.deps.Store.Pages(ctx, store.PageFilter{BotID: g.bot.ID}); err != nil {
			return g, err
		}
	}
	text := g.bot.Instructions
	for _, r := range g.routines {
		text += "\n" + r.Prompt
	}
	conns, err := s.deps.Store.Connections(ctx)
	if err != nil {
		return g, err
	}
	for _, c := range conns {
		// One for all bots is needed only when the texts speak of it.
		own := slices.Contains(g.bot.ConnectionIDs, c.ID) || slices.Contains(c.BotIDs, g.bot.ID)
		if own || c.BotIDs == nil && mentions(text, c.Name) {
			g.connections = append(g.connections, c.Name)
		}
	}
	secrets, err := s.deps.Store.Secrets(ctx)
	if err != nil {
		return g, err
	}
	for _, x := range secrets {
		own := slices.Contains(g.bot.SecretIDs, x.ID) || slices.Contains(x.BotIDs, g.bot.ID)
		if domain.SecretAllowed(x, g.bot) && (own || mentions(text, x.Name)) {
			g.secrets = append(g.secrets, x.Name)
		}
	}
	for _, r := range g.routines {
		for _, t := range r.Triggers {
			if _, ok := exportTrigger(t); !ok {
				g.leftOut = append(g.leftOut, fmt.Sprintf("“%s” also starts by one of your accounts or connections (%s). That start is not in the file.", r.Name, t.HumanText))
			}
		}
	}
	return g, nil
}

// mentions looks for a name as a whole word.
func mentions(text, name string) bool {
	if name = strings.TrimSpace(name); name == "" {
		return false
	}
	re, err := regexp.Compile(`(?i)(?:^|[^\p{L}\d_-])` + regexp.QuoteMeta(name) + `(?:$|[^\p{L}\d_-])`)
	return err == nil && re.MatchString(text)
}

func (g gathered) usesSkill(name string) bool {
	return mentions(g.bot.Instructions, "$"+name) || slices.ContainsFunc(g.routines, func(r domain.Routine) bool { return mentions(r.Prompt, "$"+name) })
}

// skillsToShare are the skills of the library, and sentences about what of
// them cannot go along.
func (s *Service) skillsToShare(ctx context.Context) (out []skills.Bundle, leftOut []string, err error) {
	if !features.On(ctx, s.deps.Store, features.Skills) {
		return nil, nil, nil
	}
	list, err := s.deps.Skills.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, sk := range list {
		// One that cannot be read does not stop the others.
		b, err := s.deps.Skills.Bundle(ctx, sk.Name)
		if err != nil {
			leftOut = append(leftOut, fmt.Sprintf("The skill $%s cannot be read: %s.", sk.Name, skills.Reason(err)))
			continue
		}
		if len(b.Skipped) > 0 {
			leftOut = append(leftOut, fmt.Sprintf("The skill $%s goes along without %s.", b.Name, someOf(b.Skipped)))
		}
		out = append(out, b)
	}
	return out, leftOut, nil
}

// someOf names the first files of a list.
func someOf(list []skills.File) string {
	var names []string
	for _, f := range list[:min(3, len(list))] {
		names = append(names, f.Path)
	}
	out := strings.Join(names, ", ")
	if more := len(list) - len(names); more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}

// cleaner takes private things out of texts.
type cleaner struct{ secrets *vault.Scrubber }

func (s *Service) cleaner(ctx context.Context) (cleaner, error) {
	sc, err := secrets.Scrubber(ctx, s.deps.Store)
	return cleaner{sc}, err
}

// clean returns the text without private things, and what they were.
func (c cleaner) clean(text string, rules []rule) (string, []hit) {
	scrubbed := c.secrets.String(text)
	out, hits := inspect(scrubbed, rules)
	if scrubbed != text {
		hits = append([]hit{{KindSecret, ""}}, hits...)
	}
	return out, hits
}

// Look says what a file of the bot would hold.
func (s *Service) Look(ctx context.Context, botID string) (Share, error) {
	g, err := s.gather(ctx, botID)
	if err != nil {
		return Share{}, err
	}
	cl, err := s.cleaner(ctx)
	if err != nil {
		return Share{}, err
	}
	library, leftOut, err := s.skillsToShare(ctx)
	if err != nil {
		return Share{}, err
	}
	g.leftOut = append(g.leftOut, leftOut...)
	out := Share{Name: g.bot.Name, FileName: fileName(g.bot.Name), Routines: []ShareRoutine{}, Skills: []ShareSkill{}, Pages: []SharePage{},
		Connections: domain.NonNil(g.connections), Secrets: domain.NonNil(g.secrets), LeftOut: domain.NonNil(g.leftOut), Findings: []Finding{}}
	seen := map[Finding]bool{}
	note := func(part, where, text string, rules []rule) {
		_, hits := cl.clean(text, rules)
		for _, h := range hits {
			f := Finding{Part: part, Where: where, Kind: h.kind, Text: h.shown()}
			if h.text == "" {
				f.Text = "The value of one of your secrets"
			}
			if !seen[f] {
				seen[f] = true
				out.Findings = append(out.Findings, f)
			}
		}
	}
	note("bot", "Name", g.bot.Name, privateRules)
	note("bot", "Role", g.bot.Role, privateRules)
	note("bot", "Instructions", g.bot.Instructions, privateRules)
	for _, name := range g.connections {
		note("bot", "Name of a connection", name, privateRules)
	}
	for _, name := range g.secrets {
		note("bot", "Name of a secret", name, privateRules)
	}
	for _, r := range g.routines {
		out.Routines = append(out.Routines, ShareRoutine{ID: r.ID, Name: r.Name, When: r.HumanSchedule})
		note("routine:"+r.ID, "Routine “"+r.Name+"”", routineText(r), privateRules)
	}
	for _, p := range g.pages {
		out.Pages = append(out.Pages, SharePage{ID: p.ID, Title: p.Title, Format: p.Format})
		note("page:"+p.ID, "Page “"+p.Title+"”", p.Title+"\n"+domain.Deref(p.Content), privateRules)
	}
	for _, b := range library {
		o := ShareSkill{Name: b.Name, Description: b.Description, Files: len(b.Files), Used: g.usesSkill(b.Name)}
		for _, f := range b.Files {
			if f.Program {
				o.Programs++
			}
			rules := keyShapes
			if !f.IsText() {
				rules = nil // but the values of the user's own secrets come out of these too
			}
			note("skill:"+b.Name, "Skill $"+b.Name+", "+f.Path, string(f.Data), rules)
		}
		out.Skills = append(out.Skills, o)
	}
	return out, nil
}

// routineText is everything of a routine that a person wrote.
func routineText(r domain.Routine) string {
	parts := []string{r.Name, r.Prompt}
	for _, t := range r.Triggers {
		if e, ok := exportTrigger(t); ok && e.Watch != nil {
			parts = append(parts, e.Watch.URL, e.Watch.Selector, e.Watch.Command, e.Watch.Path, e.Watch.Contains)
		}
	}
	return strings.Join(parts, "\n")
}

// exportTrigger is what of a trigger means something on another server.
func exportTrigger(t domain.Trigger) (trigger, bool) {
	out := trigger{Type: t.Type}
	switch {
	case t.Type == domain.TriggerSchedule && t.Schedule != nil:
		sc := *t.Schedule
		sc.Timezone = "" // of the one who imports it
		out.Schedule = &sc
	case t.Type == domain.TriggerWebhook:
	case t.Type == domain.TriggerWatch && t.Watch != nil && t.Watch.Source.Kind != domain.WatchMCP:
		w := t.Watch.Source
		out.Watch = &watch{Kind: w.Kind, URL: w.URL, Selector: w.Selector, Contains: w.Contains, Command: w.Command, Path: w.Path, EverySeconds: t.Watch.EverySeconds}
	default:
		return out, false
	}
	return out, true
}

// exportPermissions leaves out websites of the user's own network, as the
// texts do: the names of their servers are private.
func exportPermissions(p domain.BotPermissions, keepPrivate bool) permissions {
	out := permissions{ManageBots: p.ManageBots, UseComputer: p.UseComputer, Shell: p.Shell, Network: p.Network, MessageBots: p.MessageBots}
	if p.Internet != domain.InternetSites {
		return out
	}
	out.Sites = []string{}
	for _, site := range p.Sites {
		if _, hits := inspect(site, privateRules); keepPrivate || len(hits) == 0 {
			out.Sites = append(out.Sites, site)
		}
	}
	return out
}

// Export writes the file of a bot. It returns its name too.
func (s *Service) Export(ctx context.Context, botID string, ch Choice) ([]byte, string, error) {
	g, err := s.gather(ctx, botID)
	if err != nil {
		return nil, "", err
	}
	cl, err := s.cleaner(ctx)
	if err != nil {
		return nil, "", err
	}
	rules := privateRules
	if ch.KeepPrivate {
		rules = nil
	}
	clean := func(text string) string {
		out, _ := cl.clean(text, rules)
		return out
	}
	b := g.bot
	c := contents{texts: map[string]string{}}
	c.Bot = botPart{Name: cmp.Or(clean(b.Name), "Bot"), Role: clean(b.Role), Instructions: clean(b.Instructions), Approvals: b.ApprovalPreset,
		Avatar:      avatar{Emoji: domain.Deref(b.Avatar.Emoji), Colors: b.Avatar.Colors, Seed: b.Avatar.Seed, Shape: b.Avatar.Shape, Figure: b.Avatar.Figure, Picture: b.Avatar.Picture},
		Brain:       &b.Brain,
		Permissions: exportPermissions(b.Permissions, ch.KeepPrivate)}
	for _, name := range g.connections {
		c.Connections = append(c.Connections, clean(name))
	}
	for _, name := range g.secrets {
		c.Secrets = append(c.Secrets, clean(name))
	}
	for _, r := range g.routines {
		if ch.Routines != nil && !slices.Contains(*ch.Routines, r.ID) {
			continue
		}
		o := routine{Name: clean(r.Name), Prompt: clean(r.Prompt), Notify: r.Notify, Missed: r.Missed, Beside: r.Beside, MaxRuns: r.MaxRuns, Remember: r.Remember}
		for _, t := range r.Triggers {
			e, ok := exportTrigger(t)
			if !ok {
				continue
			}
			if w := e.Watch; w != nil {
				w.URL, w.Selector, w.Command, w.Path, w.Contains = clean(w.URL), clean(w.Selector), clean(w.Command), clean(w.Path), clean(w.Contains)
			}
			o.Triggers = append(o.Triggers, e)
		}
		c.Routines = append(c.Routines, o)
	}
	for _, id := range ch.Pages {
		i := slices.IndexFunc(g.pages, func(p domain.Page) bool { return p.ID == id })
		if i < 0 {
			return nil, "", store.ErrNotFound
		}
		p := g.pages[i]
		h := pageHeader{Name: p.Name, Title: clean(p.Title), Format: p.Format}
		if p.Name == pages.NameFrom(p.Title) { // it says the same as the title
			h.Name = pages.NameFrom(h.Title)
		}
		for n := 1; h.Name == "" || slices.ContainsFunc(c.Pages, func(o pageHeader) bool { return o.Name == h.Name }); n++ {
			h.Name = fmt.Sprintf("page-%d", n)
		}
		c.Pages = append(c.Pages, h)
		c.texts[h.Name] = clean(domain.Deref(p.Content))
	}
	if len(ch.Skills) > 0 && !features.On(ctx, s.deps.Store, features.Skills) {
		return nil, "", skills.ErrNotFound
	}
	for _, name := range ch.Skills {
		sk, err := s.deps.Skills.Bundle(ctx, name)
		if err != nil {
			return nil, "", err
		}
		for j, f := range sk.Files {
			sk.Files[j].Data = cl.secrets.Bytes(f.Data)
		}
		c.skills = append(c.skills, sk)
	}
	if len(c.Routines) > maxRoutines {
		return nil, "", invalid("a file holds at most %d routines: choose fewer", maxRoutines)
	}
	data, err := encode(c)
	return data, fileName(b.Name), err
}

func fileName(name string) string { return bots.HandleFrom(name) + Ending }
