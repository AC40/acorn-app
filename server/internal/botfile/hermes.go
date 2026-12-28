package botfile

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"acorn/internal/skills"
)

// A Hermes agent (github.com/NousResearch/hermes-agent) is a folder: SOUL.md
// is what it is told, cron/jobs.json are its jobs, skills/ its skills,
// memories/ what it knows, mcp.json the services it uses, and
// distribution.yaml says who made it. `hermes profile export` packs the folder
// into a tar.gz; a "distribution" is the same folder as a repository.

const (
	hermesUnpacked = 1 << 30 // what is read while looking through an archive
	hermesEntries  = 60_000
	hermesText     = 1 << 20 // one of its texts
	hermesSkills   = 40 << 20
)

// hermesFrom is what is known about an archive before it is read.
type hermesFrom struct {
	name       string // of the repository; "" = the top folder says it
	folder     string // of the agent in a repository; "" = where its SOUL.md is
	url        string
	repository bool // GitHub packed it: the top folder is "<name>-<branch>"
}

// The files of an agent that Acorn reads, below its folder.
const (
	hermesSoul     = "SOUL.md"
	hermesManifest = "distribution.yaml"
	hermesJobs     = "cron/jobs.json"
	hermesServices = "mcp.json"
	hermesBundled  = "skills/.bundled_manifest"
)

var hermesMemories = []string{"memories/MEMORY.md", "memories/USER.md", "MEMORY.md", "USER.md"}

// fromHermes reads an agent out of a tar.gz. Nothing is written to the disk.
func fromHermes(ctx context.Context, data []byte, from hermesFrom) (contents, error) {
	var names []string
	err := eachInTar(ctx, data, func(name string, _ *tar.Header, _ io.Reader) error {
		names = append(names, name)
		return nil
	})
	if err != nil {
		return contents{}, err
	}
	root, ok := hermesRoot(names, from)
	if !ok {
		return contents{}, invalid("this is not a Hermes agent: there is no SOUL.md in it")
	}
	texts := map[string]string{}
	var files []skillFile
	kept, tooMany := 0, false
	err = eachInTar(ctx, data, func(name string, h *tar.Header, r io.Reader) error {
		rel, in := strings.CutPrefix(name, root)
		if !in || h.Typeflag != tar.TypeReg {
			return nil
		}
		if rel == hermesSoul || rel == hermesManifest || rel == hermesJobs || rel == hermesServices || rel == hermesBundled || slices.Contains(hermesMemories, rel) {
			b, err := io.ReadAll(io.LimitReader(r, hermesText+1))
			if err != nil {
				return invalid("the archive is damaged")
			}
			if len(b) > hermesText || !utf8.Valid(b) {
				return invalid("%s in the archive is too large or no text", rel)
			}
			texts[rel] = string(b)
			return nil
		}
		below, in := strings.CutPrefix(rel, skillsFolder+"/")
		// What starts with a dot at the top of skills/ is bookkeeping of Hermes.
		if !in || strings.HasPrefix(below, ".") || tooMany {
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(r, hermesSkills+1))
		if err != nil {
			return invalid("the archive is damaged")
		}
		if kept += len(b); kept > hermesSkills {
			tooMany = true
			return nil
		}
		files = append(files, skillFile{path: below, data: b, executable: h.FileInfo().Mode()&0o111 != 0})
		return nil
	})
	if err != nil {
		return contents{}, err
	}

	c := contents{texts: map[string]string{}, from: Source{Kind: SourceHermes, URL: from.url}}
	about := topLevel(texts[hermesManifest])
	c.Bot.Name = cmpName(about["name"], from.name, hermesName(root, from))
	c.Bot.Role = about["description"]
	c.from.Author = about["author"]
	c.Bot.Instructions = strings.TrimSpace(texts[hermesSoul])
	// It runs commands and reads the web where it comes from. Here that is asked for.
	c.Bot.Permissions = permissions{Shell: true, Network: true}
	for _, name := range hermesMemories {
		c.memories = append(c.memories, memoryEntries(texts[name])...)
	}
	c.Secrets = envNames(texts[hermesManifest])
	c.Connections = serviceNames(texts[hermesServices])
	var left int
	c.Routines, left = hermesRoutines(texts[hermesJobs])
	if left > 0 {
		c.notes = append(c.notes, fmt.Sprintf("%s of the agent %s left out: Acorn cannot read when %s, or %s a script without the agent.",
			count(left, "job"), plural(left, "is", "are"), plural(left, "it starts", "they start"), plural(left, "it runs", "they run")))
	}
	if len(c.Routines) > maxRoutines {
		c.notes = append(c.notes, fmt.Sprintf("The agent has more jobs than a bot file holds: only the first %d are here.", maxRoutines))
		c.Routines = c.Routines[:maxRoutines]
	}
	if tooMany {
		c.notes = append(c.notes, fmt.Sprintf("Its skills are larger than %d MB together, so they are left out.", hermesSkills>>20))
	} else {
		bundled := bundledNames(texts[hermesBundled])
		var notes []string
		c.found, notes = foundSkills(ctx, files, func(name string) bool { return bundled[name] })
		c.notes = append(c.notes, notes...)
	}
	return c, nil
}

// eachInTar goes through the files of a tar.gz. A reader is only valid during the call.
func eachInTar(ctx context.Context, data []byte, fn func(name string, h *tar.Header, r io.Reader) error) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return invalid("this is not a bot file")
	}
	limited := &io.LimitedReader{R: gz, N: hermesUnpacked}
	tr := tar.NewReader(limited)
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if limited.N <= 0 || n > hermesEntries {
			return invalid("there is too much in this archive: export the agent without its chats, or ask the agent itself")
		}
		if err != nil {
			if n == 0 {
				return invalid("this is not a bot file")
			}
			return invalid("the archive is damaged")
		}
		name, ok := skills.CleanPath(h.Name)
		if !ok {
			continue
		}
		if err := fn(name, h, tr); err != nil {
			return err
		}
	}
}

// hermesRoot is the folder of the agent in an archive, with a slash at its
// end ("" = the top). It is where the SOUL.md nearest to the top lies.
func hermesRoot(names []string, from hermesFrom) (string, bool) {
	if from.repository && from.folder != "" {
		for _, n := range names {
			top, rest, _ := strings.Cut(n, "/")
			if rest == from.folder+"/"+hermesSoul {
				return top + "/" + from.folder + "/", true
			}
		}
		return "", false
	}
	best, depth := "", -1
	for _, n := range names {
		if path.Base(n) != hermesSoul {
			continue
		}
		if d := strings.Count(n, "/"); depth < 0 || d < depth {
			best, depth = strings.TrimSuffix(n, hermesSoul), d
		}
	}
	// Deeper down it belongs to something else: a skill, a copy, a session.
	return best, depth >= 0 && depth <= 2
}

// hermesName is the name the folder gives the agent.
func hermesName(root string, from hermesFrom) string {
	name := path.Base(strings.TrimSuffix(root, "/"))
	if name == "." || name == "default" || from.repository && strings.Count(root, "/") == 1 {
		return "Hermes"
	}
	return name
}

func cmpName(names ...string) string {
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			return n
		}
	}
	return ""
}

// memoryEntries are the single things in a memory file of Hermes: they stand
// between lines with "§".
func memoryEntries(text string) (out []string) {
	var entry []string
	flush := func() {
		if e := strings.TrimSpace(strings.Join(entry, "\n")); e != "" {
			out = append(out, e)
		}
		entry = nil
	}
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) == "§" {
			flush()
			continue
		}
		entry = append(entry, l)
	}
	flush()
	return out
}

var (
	yamlScalar = regexp.MustCompile(`^([A-Za-z_][\w.-]*)\s*:\s*(.*)$`)
	yamlEnv    = regexp.MustCompile(`^\s+-\s*name\s*:\s*(.+)$`)
)

// bundledNames are the skills that came with Hermes itself: one in each line
// of its list, with or without ":hash" after it.
func bundledNames(text string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		if name, _, _ := strings.Cut(strings.TrimSpace(l), ":"); name != "" {
			out[strings.TrimSpace(name)] = true
		}
	}
	return out
}

// topLevel reads the "key: value" lines at the left edge of a YAML text. It
// is no YAML parser: lists, maps and texts of several lines are not read.
func topLevel(text string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if m := yamlScalar.FindStringSubmatch(l); m != nil {
			out[m[1]] = yamlValue(m[2])
		}
	}
	return out
}

func yamlValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		var s string
		if v[0] == '"' && json.Unmarshal([]byte(v), &s) == nil {
			return s
		}
		return v[1 : len(v)-1]
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	if v == "|" || v == ">" || strings.HasPrefix(v, "#") {
		return ""
	}
	return v
}

// envNames are the names under env_requires: the keys the agent wants.
func envNames(manifest string) (out []string) {
	inside := false
	for _, l := range strings.Split(strings.ReplaceAll(manifest, "\r\n", "\n"), "\n") {
		if l != "" && l[0] != ' ' && l[0] != '\t' && l[0] != '-' && l[0] != '#' {
			inside = strings.HasPrefix(l, "env_requires")
			continue
		}
		if m := yamlEnv.FindStringSubmatch(l); inside && m != nil && len(out) < maxNames {
			if name := yamlValue(m[1]); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

// serviceNames are the MCP servers in a mcp.json.
func serviceNames(text string) (out []string) {
	var file struct {
		A map[string]json.RawMessage `json:"mcpServers"`
		B map[string]json.RawMessage `json:"mcp_servers"`
		C map[string]json.RawMessage `json:"servers"`
	}
	if json.Unmarshal([]byte(text), &file) != nil {
		return nil
	}
	for _, m := range []map[string]json.RawMessage{file.A, file.B, file.C} {
		for name := range m {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	if len(out) > maxNames {
		out = out[:maxNames]
	}
	return out
}

// hermesJob is one entry of cron/jobs.json, as far as it means something here.
type hermesJob struct {
	Name     string          `json:"name"`
	Prompt   string          `json:"prompt"`
	Skill    string          `json:"skill"`
	Skills   []string        `json:"skills"`
	NoAgent  bool            `json:"no_agent"`
	Schedule json.RawMessage `json:"schedule"`
	Timezone string          `json:"timezone"`
}

// hermesRoutines turns jobs into routines. left is how many could not come.
func hermesRoutines(text string) (out []routine, left int) {
	if strings.TrimSpace(text) == "" {
		return nil, 0
	}
	var file struct {
		Jobs []hermesJob `json:"jobs"`
	}
	if json.Unmarshal([]byte(text), &file) != nil && json.Unmarshal([]byte(text), &file.Jobs) != nil {
		return nil, 0
	}
	for i, j := range file.Jobs {
		names := j.Skills
		if j.Skill != "" {
			names = append([]string{j.Skill}, names...)
		}
		prompt := strings.TrimSpace(j.Prompt)
		for k := len(names) - 1; k >= 0; k-- {
			if skills.ValidName(names[k]) {
				prompt = strings.TrimSpace("Use the skill $" + names[k] + ".\n\n" + prompt)
			}
		}
		t, ok := hermesStart(j.Schedule, j.Timezone)
		if !ok || j.NoAgent || prompt == "" {
			left++
			continue
		}
		name := strings.TrimSpace(j.Name)
		if name == "" {
			name = fmt.Sprintf("Job %d", i+1)
		}
		out = append(out, routine{Name: name, Prompt: prompt, Triggers: []trigger{t}})
	}
	return out, left
}

var fiveFields = regexp.MustCompile(`^\s*(\S+\s+){4}\S+\s*$`)

// hermesStart reads {"kind": "cron", "expr": …} or {"kind": "interval",
// "minutes": …}. A job that runs once has had its time.
func hermesStart(raw json.RawMessage, zone string) (trigger, bool) {
	var s struct {
		Kind    string  `json:"kind"`
		Expr    string  `json:"expr"`
		Minutes float64 `json:"minutes"`
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil && fiveFields.MatchString(plain) {
		return atCron(plain, zone), true
	}
	if json.Unmarshal(raw, &s) != nil {
		return trigger{}, false
	}
	switch {
	case s.Kind == "cron" && fiveFields.MatchString(s.Expr):
		return atCron(s.Expr, zone), true
	case s.Kind == "interval" && s.Minutes >= 1:
		return every(int64(s.Minutes)), true
	}
	return trigger{}, false
}
