package botfile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"acorn/internal/skills"
)

// What a bot said about itself. The user sends the bot a prompt that the apps
// hold (BotImportText in AcornKit) and pastes its answer: one JSON object.
// Bots are loose with such a form, so it is read loosely: a text where a list
// should be, a name in an object, words around the block.

// answer is that object.
type answer struct {
	Name         looseText `json:"name"`
	Role         looseText `json:"role"`
	Description  looseText `json:"description"` // some say this for the role
	Instructions looseText `json:"instructions"`
	Memories     looseList `json:"memories"`
	Routines     many[struct {
		Name         looseText `json:"name"`
		Prompt       looseText `json:"prompt"`
		Cron         looseText `json:"cron"`
		Timezone     looseText `json:"timezone"`
		EveryMinutes float64   `json:"everyMinutes"`
	}] `json:"routines"`
	Skills many[struct {
		Name         looseText `json:"name"`
		Description  looseText `json:"description"`
		Instructions looseText `json:"instructions"`
	}] `json:"skills"`
	Connections looseList `json:"connections"`
	Secrets     looseList `json:"secrets"`
	Abilities   struct {
		Commands looseBool `json:"commands"`
		Internet looseBool `json:"internet"`
	} `json:"abilities"`
}

// maxBraces is how many places in a text are tried as the start of the object.
const maxBraces = 200

var curlyQuotes = strings.NewReplacer("“", `"`, "”", `"`, "„", `"`, "‘", "'", "’", "'")

// fromAnswer reads the object out of a text. errNoBot: there is none.
func fromAnswer(ctx context.Context, text string) (contents, error) {
	a, ok := findAnswer(text)
	if !ok {
		// A chat app can have turned the quotes into curly ones.
		if a, ok = findAnswer(curlyQuotes.Replace(text)); !ok {
			return contents{}, errNoBot
		}
	}
	c := contents{texts: map[string]string{}, from: Source{Kind: SourceAnswer}}
	c.Bot.Name = oneLine(string(a.Name), 79)
	c.Bot.Role = cmpName(string(a.Role), string(a.Description))
	c.Bot.Instructions = strings.TrimSpace(string(a.Instructions))
	c.Bot.Permissions = permissions{Shell: bool(a.Abilities.Commands), Network: bool(a.Abilities.Internet)}
	c.memories = a.Memories
	c.Connections = names(a.Connections, nil)
	written := false
	c.Secrets = names(a.Secrets, &written)
	if written {
		c.notes = append(c.notes, "The answer wrote out something that looks like a password or a key. It is left out here. Change it where it is used: the other app has shown it in a chat.")
	}
	left := 0
	for i, r := range a.Routines {
		prompt := strings.TrimSpace(string(r.Prompt))
		if prompt == "" || len(c.Routines) == maxRoutines {
			left++
			continue
		}
		out := routine{Name: cmpName(oneLine(string(r.Name), 79), fmt.Sprintf("Routine %d", i+1)), Prompt: prompt}
		switch {
		case fiveFields.MatchString(string(r.Cron)):
			out.Triggers = []trigger{atCron(string(r.Cron), string(r.Timezone))}
		case r.EveryMinutes >= 1:
			out.Triggers = []trigger{every(int64(r.EveryMinutes))}
		}
		c.Routines = append(c.Routines, out)
	}
	if left > 0 {
		c.notes = append(c.notes, fmt.Sprintf("%s of the answer %s left out: %s.", count(left, "routine"), plural(left, "is", "are"), plural(left, "it says nothing to do", "they say nothing to do, or they are more than a bot can bring")))
	}
	var files []skillFile
	taken := map[string]bool{}
	for _, s := range a.Skills {
		name, body := skillName(string(s.Name)), strings.TrimSpace(string(s.Instructions))
		if name == "" || body == "" || taken[name] {
			continue
		}
		taken[name] = true
		about := cmpName(oneLine(string(s.Description), skills.MaxDescriptionLen-1), oneLine(string(s.Name), skills.MaxDescriptionLen-1))
		files = append(files, skillFile{path: name + "/" + skills.FileName, data: []byte("---\nname: " + name + "\ndescription: " + strconv.Quote(about) + "\n---\n\n" + body + "\n")})
	}
	var notes []string
	c.found, notes = foundSkills(ctx, files, nil)
	c.notes = append(c.notes, notes...)
	if c.Bot.Name == "" {
		return contents{}, invalid("the answer does not say the name of the bot")
	}
	return c, nil
}

// findAnswer looks for the first object in a text that describes a bot.
func findAnswer(text string) (answer, bool) {
	at := 0
	for range maxBraces {
		i := strings.IndexByte(text[at:], '{')
		if i < 0 {
			break
		}
		at += i
		var keys map[string]json.RawMessage
		if json.NewDecoder(strings.NewReader(text[at:])).Decode(&keys) == nil && describesBot(keys) {
			var a answer
			if json.NewDecoder(strings.NewReader(text[at:])).Decode(&a) == nil {
				return a, true
			}
		}
		at++
	}
	return answer{}, false
}

func describesBot(keys map[string]json.RawMessage) bool {
	_, name := keys["name"]
	_, told := keys["instructions"]
	_, role := keys["role"]
	return name && (told || role)
}

var notInName = regexp.MustCompile(`[^a-z0-9]+`)

// skillName makes a name that a skill may have out of any title.
func skillName(title string) string {
	name := strings.Trim(notInName.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(name) > skills.MaxNameLen {
		name = strings.Trim(name[:skills.MaxNameLen], "-")
	}
	return name
}

// names cleans a list of names. secret is set when one of them looks like a
// password or a key; that one is left out.
func names(list []string, secret *bool) []string {
	var out []string
	for _, n := range list {
		n = oneLine(n, 79)
		switch {
		case n == "" || slices.Contains(out, n) || len(out) == maxNames:
		case secret != nil && HoldsSecret(n):
			*secret = true
		default:
			out = append(out, n)
		}
	}
	return out
}

// looseText is a text, also when the bot wrote a list of lines or a number.
type looseText string

func (t *looseText) UnmarshalJSON(b []byte) error {
	var s string
	var list []string
	switch {
	case json.Unmarshal(b, &s) == nil:
	case json.Unmarshal(b, &list) == nil:
		s = strings.Join(list, "\n")
	case bytes.HasPrefix(b, []byte("{")) || bytes.HasPrefix(b, []byte("[")) || string(b) == "null":
	default:
		s = string(b) // a number, true
	}
	*t = looseText(s)
	return nil
}

// looseList is a list of texts, also when the bot wrote objects with a name
// or a text in them, or one text with a line for each.
type looseList []string

func (l *looseList) UnmarshalJSON(b []byte) error {
	var entries []json.RawMessage
	var s string
	switch {
	case json.Unmarshal(b, &entries) == nil:
	case json.Unmarshal(b, &s) == nil:
		for _, line := range strings.Split(s, "\n") {
			if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•")); line != "" {
				*l = append(*l, line)
			}
		}
		return nil
	default:
		return nil
	}
	for _, e := range entries {
		var text looseText
		var fields map[string]looseText
		if bytes.HasPrefix(bytes.TrimSpace(e), []byte("{")) && json.Unmarshal(e, &fields) == nil {
			for _, key := range []string{"text", "content", "name", "memory", "fact", "value", "title"} {
				if text = fields[key]; text != "" {
					break
				}
			}
		} else {
			_ = json.Unmarshal(e, &text)
		}
		if strings.TrimSpace(string(text)) != "" {
			*l = append(*l, string(text))
		}
	}
	return nil
}

// looseBool is true also for "yes".
type looseBool bool

func (v *looseBool) UnmarshalJSON(b []byte) error {
	switch strings.ToLower(strings.Trim(string(b), `" `)) {
	case "true", "yes", "1":
		*v = true
	}
	return nil
}

// many is a list of objects. What is no object in it is left out, and
// something else than a list is an empty one.
type many[T any] []T

func (m *many[T]) UnmarshalJSON(b []byte) error {
	var entries []json.RawMessage
	if json.Unmarshal(b, &entries) != nil {
		return nil
	}
	for _, e := range entries {
		var one T
		if bytes.HasPrefix(bytes.TrimSpace(e), []byte("{")) && json.Unmarshal(e, &one) == nil {
			*m = append(*m, one)
		}
	}
	return nil
}
