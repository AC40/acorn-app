package sourcetext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

// maxPage is the most a page fetch reads.
const maxPage = 4 << 20

// Page gets a page as text: HTML is turned into its visible text
// (only the part the selector picks, when set); JSON is pretty-printed.
func Page(ctx context.Context, client *http.Client, rawURL, selector string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Acorn-Watch/1.0")
	req.Header.Set("Accept", "text/html,application/json,text/plain;q=0.9,*/*;q=0.5")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not load the page: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("the page answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return "", fmt.Errorf("could not read the page: %v", err)
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isHTML := ct == "text/html" || ct == "application/xhtml+xml" ||
		(ct == "" && bytes.Contains(bytes.ToLower(body[:min(len(body), 512)]), []byte("<html")))
	if isHTML {
		return htmlText(body, selector)
	}
	if selector != "" {
		return "", fmt.Errorf("the page is not HTML (%s), so the CSS selector cannot be used", ct)
	}
	if !utf8.Valid(body) {
		sum := sha256.Sum256(body)
		return fmt.Sprintf("(binary content, %s, sha256 %s)", Size(int64(len(body))), hex.EncodeToString(sum[:8])), nil
	}
	return JSON(string(body)), nil
}

var skipTags = map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "svg": true, "head": true, "iframe": true}

var blockTags = map[string]bool{"p": true, "div": true, "li": true, "ul": true, "ol": true, "br": true, "tr": true, "table": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "section": true, "article": true, "header": true,
	"footer": true, "nav": true, "main": true, "aside": true, "pre": true, "blockquote": true, "dt": true, "dd": true, "dl": true,
	"hr": true, "form": true, "fieldset": true, "figure": true, "figcaption": true, "td": true, "th": true, "body": true, "title": true}

// htmlText returns the visible text of a page, or of the elements a CSS
// selector picks.
func htmlText(body []byte, selector string) (string, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("could not read the page: %v", err)
	}
	if selector == "" {
		return nodeText(doc), nil
	}
	sel, err := cascadia.ParseGroup(selector)
	if err != nil {
		return "", fmt.Errorf("the CSS selector %q is not valid: %v", selector, err)
	}
	nodes := cascadia.QueryAll(doc, sel)
	if len(nodes) == 0 {
		return "", fmt.Errorf("the CSS selector %q matched nothing on the page", selector)
	}
	parts := make([]string, 0, len(nodes))
	for _, n := range nodes {
		parts = append(parts, nodeText(n))
	}
	return strings.Join(parts, "\n"), nil
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			// Whitespace only marks a gap between words; lines are
			// tidied below.
			b.WriteString(" " + strings.Join(strings.Fields(n.Data), " ") + " ")
			return
		case html.ElementNode:
			if skipTags[n.Data] {
				return
			}
		}
		block := n.Type == html.ElementNode && blockTags[n.Data]
		if block {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			b.WriteString("\n")
		}
	}
	walk(n)
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}
