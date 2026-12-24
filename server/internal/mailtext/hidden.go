package mailtext

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

// A mail can hold words that a mail program does not show: the preview line
// of a newsletter, or an order for the assistant that reads the mail. The
// reader and their bot must see the same mail, so such words are left out.
// Words in the colour of the background, or hidden by a rule in a <style>
// block, are not found.

var (
	hiddenStyle = regexp.MustCompile(`(?i)(^|[;\s"'])(display\s*:\s*none|visibility\s*:\s*(hidden|collapse)|font-size\s*:\s*0*\.?0+\s*(px|pt|em|rem|%)?\s*(!important\s*)?($|;|"|')|opacity\s*:\s*0*\.?0+\s*(!important\s*)?($|;|"|')|mso-hide\s*:\s*all|max-height\s*:\s*0(px)?\s*(!important\s*)?($|;|"|'))`)
	maybeHidden = regexp.MustCompile(`(?i)<[^>]*(\shidden\b|display\s*:|visibility\s*:|font-size\s*:\s*0*\.?0|opacity\s*:|mso-hide|max-height\s*:)`)
)

// seen leaves out the parts of an HTML mail that are not shown.
func seen(h string) string {
	if !maybeHidden.MatchString(h) {
		return h
	}
	doc, err := html.Parse(strings.NewReader(h))
	if err != nil {
		return h
	}
	var drop []*html.Node
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && slices.ContainsFunc(c.Attr, hides) {
				drop = append(drop, c)
				continue
			}
			walk(c)
		}
	}
	walk(doc)
	if len(drop) == 0 {
		return h
	}
	for _, n := range drop {
		n.Parent.RemoveChild(n)
	}
	var b strings.Builder
	if html.Render(&b, doc) != nil {
		return h
	}
	return b.String()
}

func hides(a html.Attribute) bool {
	switch strings.ToLower(a.Key) {
	case "hidden":
		return true
	case "style":
		return hiddenStyle.MatchString(a.Val)
	}
	return false
}
