package botfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A bot of the Grok marketplace has a public page
// (grok.com/marketplace/bots/<name>). It shows what the bot is for, what it
// knows, the names of its playbooks and apps, and its jobs. That is not the
// whole bot: the steps of a playbook are not on the page. So this is an
// estimate, and the review says so.

// grokPage is what such a page shows.
type grokPage struct {
	name, about, author string
	knows               []string
	// Two texts each: the name and what the page says about it.
	playbooks, jobs, apps [][2]string
}

// The parts of the page, by the id of their heading.
const (
	grokKnows     = "knows"
	grokPlaybooks = "skills"
	grokJobs      = "routines"
	grokApps      = "integrations"
)

func fromGrok(page []byte, link string) (contents, error) {
	g, ok := readGrokPage(page)
	if !ok {
		return contents{}, invalid("Acorn found no bot on this page. The marketplace may have changed how it shows one: ask the bot itself instead")
	}
	c := contents{texts: map[string]string{}, from: Source{Kind: SourceGrok, URL: link, Author: g.author}}
	c.Bot.Name = g.name
	c.Bot.Role = firstSentence(g.about)
	c.Bot.Instructions = g.about
	// A bot there has a computer in the cloud. Here that is asked for.
	c.Bot.Permissions = permissions{Shell: true, Network: true}
	c.memories = g.knows
	if len(g.playbooks) > 0 {
		var b strings.Builder
		b.WriteString("\n\n## Playbooks it had at Grok\n\nOnly what they are for came along, not their steps.\n")
		for _, p := range g.playbooks {
			b.WriteString("\n- " + p[0])
			if p[1] != "" {
				b.WriteString(": " + p[1])
			}
		}
		c.Bot.Instructions = strings.TrimSpace(c.Bot.Instructions + b.String())
		c.notes = append(c.notes, fmt.Sprintf("The page names %s, but not %s. What %s for is at the end of the instructions.",
			count(len(g.playbooks), "playbook"), plural(len(g.playbooks), "its steps", "their steps"), plural(len(g.playbooks), "it is", "they are")))
	}
	for _, j := range g.jobs {
		if len(c.Routines) == maxRoutines {
			break
		}
		r := routine{Name: j[0], Prompt: j[1]}
		if m := grokCron.FindStringSubmatch(j[1]); m != nil {
			r.Triggers = []trigger{atCron(m[1], "")}
			if rest := strings.TrimSpace(m[2]); rest != "" {
				r.Prompt = rest
			}
		}
		if r.Prompt == "" {
			r.Prompt = j[0]
		}
		c.Routines = append(c.Routines, r)
	}
	for _, a := range g.apps {
		if len(c.Connections) < maxNames {
			c.Connections = append(c.Connections, a[0])
		}
	}
	c.notes = append(c.notes, "This is what its public page shows. The bot at Grok can know and do more: to bring all of it, ask the bot itself.")
	return c, nil
}

// fromGrokShare reads the page of a shared bot. It names the bot and says
// what it is for; the rest opens only in the app of Grok.
func fromGrokShare(page []byte, link string) (contents, error) {
	g, ok := readGrokShare(page)
	if !ok {
		return contents{}, invalid("Acorn found no bot on this page. Grok may have changed how it shows one: ask the bot itself instead")
	}
	c := contents{texts: map[string]string{}, from: Source{Kind: SourceGrok, URL: link, Author: g.author}}
	c.Bot.Name = g.name
	c.Bot.Role = firstSentence(g.about)
	c.Bot.Instructions = g.about
	c.Bot.Permissions = permissions{Shell: true, Network: true}
	c.notes = append(c.notes, "The link of a shared bot shows only its name and what it is for. Its instructions, skills and routines are not public: to bring them, add the bot in Grok and ask it there.")
	return c, nil
}

// grokShared is the data of a shared bot, as its page brings it for the
// browser.
type grokShared struct {
	Name   string `json:"botName"`
	About  string `json:"description"`
	Author string `json:"sharerName"`
}

// flightShared finds that data: the object around the first "botName".
func flightShared(flight string) (grokShared, bool) {
	at := strings.Index(flight, `"botName":`)
	for i := at; i >= 0 && i > at-4000; i-- {
		if flight[i] != '{' {
			continue
		}
		var g grokShared
		if json.NewDecoder(strings.NewReader(flight[i:])).Decode(&g) == nil && g.Name != "" {
			return g, true
		}
	}
	return grokShared{}, false
}

func readGrokShare(page []byte) (grokPage, bool) {
	var g grokPage
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return g, false
	}
	var short, flight string
	// What the page shows: the name, "by <first name>", what it is for.
	var under []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Meta:
				if attr(n, "name") == "description" {
					short = strings.TrimSpace(attr(n, "content"))
				}
			case atom.H1:
				if g.name == "" {
					g.name = textOf(n)
					for s := n.NextSibling; s != nil && s.DataAtom == atom.P; s = s.NextSibling {
						under = append(under, textOf(s))
					}
				}
			case atom.Script:
				if n.FirstChild != nil {
					flight += flightText(n.FirstChild.Data)
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(under) > 0 {
		if by, ok := strings.CutPrefix(under[0], "by "); ok {
			g.author, under = strings.TrimSpace(by), under[1:]
		}
	}
	if len(under) > 0 {
		g.about = under[0]
	}
	// The data has the whole name of the maker, and the text uncut. It counts
	// only when it is that of the bot the page shows.
	if d, ok := flightShared(flight); ok && (g.name == "" || strings.TrimSpace(d.Name) == g.name) {
		g.name = strings.TrimSpace(d.Name)
		if a := strings.TrimSpace(d.Author); a != "" {
			g.author = a
		}
		if a := strings.TrimSpace(d.About); a != "" {
			g.about = a
		}
	}
	if g.about == "" {
		g.about = short
	}
	return g, g.name != "" && g.about != ""
}

// grokCron reads "Cron 44 8 * * 1-5 (weekdays 8:44 local). Scans …".
var grokCron = regexp.MustCompile(`(?is)^\s*cron:?\s+((?:[\d*/,\-A-Za-z?]+\s+){4}[\d*/,\-A-Za-z?]+)\s*(?:\([^)]*\))?[.:;,]?\s*(.*)$`)

// firstSentence is the start of a text, for the line under a name.
func firstSentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i >= 10 && i < 199 {
		return s[:i+1]
	}
	return s
}

func readGrokPage(page []byte) (grokPage, bool) {
	var g grokPage
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return g, false
	}
	var title, flight string
	var walk func(n *html.Node, part string)
	walk = func(n *html.Node, part string) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Meta:
				switch attr(n, "name") + attr(n, "property") {
				case "description":
					g.about = strings.TrimSpace(attr(n, "content"))
				case "og:title":
					title = attr(n, "content")
				}
			case atom.H1:
				if g.name == "" {
					g.name = textOf(n)
				}
			case atom.Dt:
				if strings.EqualFold(textOf(n), "Made by") {
					for s := n.NextSibling; s != nil; s = s.NextSibling {
						if s.DataAtom == atom.Dd {
							g.author = textOf(s)
							break
						}
					}
				}
			case atom.Script:
				if n.FirstChild != nil {
					flight += flightText(n.FirstChild.Data)
				}
				return
			case atom.Section:
				part = attr(n, "aria-labelledby")
			case atom.Li:
				var texts []string
				paragraphs(n, &texts)
				if len(texts) == 0 {
					break
				}
				pair := [2]string{texts[0], strings.Join(texts[1:], " ")}
				switch part {
				case grokKnows:
					g.knows = append(g.knows, strings.Join(texts, " "))
				case grokPlaybooks:
					g.playbooks = append(g.playbooks, pair)
				case grokJobs:
					g.jobs = append(g.jobs, pair)
				case grokApps:
					g.apps = append(g.apps, pair)
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, part)
		}
	}
	walk(doc, "")
	if g.name == "" {
		g.name, _, _ = strings.Cut(title, " · ")
		g.name = strings.TrimSpace(g.name)
	}
	// The page shows the first few things the bot knows; all of them are in
	// the data that it brings for its "Show all" button.
	if all := flightNotes(flight); len(all) > 0 && len(all) >= len(g.knows) {
		g.knows = all
	}
	found := g.about != "" || len(g.knows)+len(g.playbooks)+len(g.jobs) > 0
	return g, g.name != "" && found
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// textOf is what an element says, on one line.
func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.DataAtom == atom.Script || n.DataAtom == atom.Style || n.DataAtom == atom.Svg {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// paragraphs are the texts of the <p> elements in a list entry.
func paragraphs(n *html.Node, out *[]string) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.P {
			if t := textOf(c); t != "" {
				*out = append(*out, t)
			}
			continue
		}
		paragraphs(c, out)
	}
}

var flightPush = regexp.MustCompile(`(?s)^\s*self\.__next_f\.push\((\[.*\])\)\s*;?\s*$`)

// flightText is the text that one script of the page hands to its framework.
func flightText(script string) string {
	m := flightPush.FindStringSubmatch(script)
	if m == nil {
		return ""
	}
	var call []json.RawMessage
	var text string
	if json.Unmarshal([]byte(m[1]), &call) != nil || len(call) < 2 || json.Unmarshal(call[1], &text) != nil {
		return ""
	}
	return text
}

// flightNotes is the list after "notes": in that text.
func flightNotes(flight string) []string {
	const key = `"notes":`
	i := strings.Index(flight, key)
	if i < 0 {
		return nil
	}
	var notes []string
	if json.NewDecoder(strings.NewReader(flight[i+len(key):])).Decode(&notes) != nil {
		return nil
	}
	for i, n := range notes {
		if !flightRef.MatchString(n) {
			continue
		}
		// A long text stands in a row of its own, and "$62" points to it.
		text, ok := flightRow(flight, n[1:])
		if !ok {
			return nil // better the few that show than a list with holes
		}
		notes[i] = text
	}
	return notes
}

var flightRef = regexp.MustCompile(`^\$[0-9a-f]{1,8}$`)

// flightRow is the text of the row "<id>:T<length in hex>,<text>".
func flightRow(flight, id string) (string, bool) {
	head := id + ":T"
	at := -1
	if strings.HasPrefix(flight, head) {
		at = len(head)
	} else if i := strings.Index(flight, "\n"+head); i >= 0 {
		at = i + 1 + len(head)
	}
	if at < 0 {
		return "", false
	}
	size, rest, ok := strings.Cut(flight[at:], ",")
	n, err := strconv.ParseInt(size, 16, 32)
	if !ok || err != nil || n < 0 || int(n) > len(rest) {
		return "", false
	}
	return rest[:n], utf8.ValidString(rest[:n])
}
