package mailtext

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func FromHTML(h string) string {
	if !strings.Contains(h, "<") {
		return TrimQuoted(h)
	}
	if t := join(own(render(h, true), true)); t != "" {
		return t
	}
	return Whole(h)
}

func Whole(h string) string {
	if !strings.Contains(h, "<") {
		return strings.TrimSpace(h)
	}
	return join(render(h, false))
}

func render(h string, boxes bool) []string {
	w := &writer{boxes: boxes}
	doc, err := parse(h)
	cut := err != nil
	for n := len(h) / 2; err != nil; n /= 2 {
		// The parser refuses a mail that is nested too deeply. Its start is
		// not, and there stands what is new.
		doc, err = parse(h[:n])
	}
	w.children(doc)
	w.newline()
	if cut {
		w.lines = append(w.lines, "", "[The rest of the mail was cut off.]")
	}
	return w.lines
}

func parse(h string) (*html.Node, error) {
	return html.ParseWithOptions(strings.NewReader(h), html.ParseOptionEnableScripting(false))
}

var notShown = map[atom.Atom]bool{atom.Head: true, atom.Title: true, atom.Script: true, atom.Style: true, atom.Template: true, atom.Iframe: true, atom.Noembed: true, atom.Noframes: true}

var blocks = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Tr: true, atom.Table: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Ul: true, atom.Ol: true, atom.Pre: true, atom.Section: true, atom.Article: true, atom.Header: true, atom.Footer: true}

type writer struct {
	lines []string
	line  strings.Builder
	depth int
	boxes bool
}

var spaces = regexp.MustCompile(`[ \t\r\x{00a0}]+`)

func (w *writer) newline() {
	l := strings.Repeat("> ", min(w.depth, 5)) + strings.TrimSpace(spaces.ReplaceAllString(w.line.String(), " "))
	w.line.Reset()
	w.lines = append(w.lines, strings.TrimSpace(l))
}

func (w *writer) text(s string) {
	for i, l := range strings.Split(s, "\n") {
		if i > 0 {
			w.newline()
		}
		w.line.WriteString(l)
	}
}

func (w *writer) children(n *html.Node) {
	for c := range n.ChildNodes() {
		w.node(c)
	}
}

func (w *writer) node(n *html.Node) {
	if n.Type == html.TextNode {
		w.text(n.Data)
	}
	if n.Type != html.ElementNode || notShown[n.DataAtom] || slices.ContainsFunc(n.Attr, hides) {
		return
	}
	switch {
	case n.DataAtom == atom.Br || n.DataAtom == atom.Hr:
		w.newline()
	case n.DataAtom == atom.Li:
		w.text("\n• ")
		w.children(n)
	case n.DataAtom == atom.A:
		w.link(n)
	case n.DataAtom == atom.Blockquote:
		w.quote(func() { w.children(n) })
	case w.boxes && n.DataAtom == atom.Div && hasClass(n, "moz-cite-prefix"):
		w.quote(func() { w.children(n) })
	case w.boxes && n.DataAtom == atom.Div && hasClass(n, "gmail_quote", "zmail_extra"):
		w.box(n)
	case blocks[n.DataAtom]:
		w.newline()
		w.children(n)
		w.newline()
	default:
		w.children(n)
	}
}

func (w *writer) quote(f func()) {
	w.newline()
	w.depth++
	f()
	w.newline()
	w.depth--
}

func (w *writer) box(n *html.Node) {
	c := n.FirstChild
	w.quote(func() {
		for ; c != nil && c.DataAtom != atom.Blockquote; c = c.NextSibling {
			w.node(c)
		}
	})
	for ; c != nil; c = c.NextSibling {
		w.node(c)
	}
	w.newline()
}

func (w *writer) link(n *html.Node) {
	href := strings.TrimSpace(attr(n, "href"))
	if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
		w.children(n)
		return
	}
	in := &writer{boxes: w.boxes}
	in.children(n)
	in.newline()
	if text := join(in.lines); text != "" && text != href {
		href = text + " (" + href + ")"
	}
	w.text(href)
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, names ...string) bool {
	return slices.ContainsFunc(strings.Fields(attr(n, "class")), func(c string) bool { return slices.Contains(names, strings.ToLower(c)) })
}

var manyBlank = regexp.MustCompile(`\n{3,}`)

func join(lines []string) string {
	return strings.TrimSpace(manyBlank.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}
