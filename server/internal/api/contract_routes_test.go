package api_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

var (
	quotedRoute = regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /[^" ]*)"`)
	codeSpan    = regexp.MustCompile("`([^`]+)`")
	pathName    = regexp.MustCompile(`\{[^}]*\}`)
	firstWord   = regexp.MustCompile(`^[A-Z][a-z]*`)
	method      = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE)$`)
)

// goSources returns the text of all Go files of the server but tests.
func goSources(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// serverRoutes are the routes the server registers, as "GET /api/bots/{}",
// with the file that does it.
func serverRoutes(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for file, src := range goSources(t) {
		for _, m := range quotedRoute.FindAllStringSubmatch(src, -1) {
			out[pathName.ReplaceAllString(m[1], "{}")] = file
		}
	}
	for r := range out {
		if _, path, _ := strings.Cut(r, " "); !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/hooks/") || strings.HasPrefix(path, "/api/v1/") {
			delete(out, r) // pages for a browser, and what others serve
		}
	}
	if len(out) < 250 {
		t.Fatalf("found only %d routes: does the pattern still fit the source?", len(out))
	}
	return out
}

// documentedRoutes are the routes that docs/PROTOCOL.md names: in tables
// ("| GET | `/api/bots` |", "| GET, PUT | …") and in text ("`GET /api/bots`").
func documentedRoutes(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("../../../docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	add := func(methods, path string) {
		path, _, _ = strings.Cut(path, "?")
		for _, m := range strings.FieldsFunc(methods, func(r rune) bool { return strings.ContainsRune(" ,/|", r) }) {
			if method.MatchString(m) && strings.HasPrefix(path, "/") {
				out[m+" "+pathName.ReplaceAllString(path, "{}")] = true
			}
		}
	}
	for line := range strings.Lines(string(b)) {
		spans := codeSpan.FindAllStringSubmatch(line, -1)
		if cells := strings.Split(line, "|"); len(cells) > 2 && strings.TrimSpace(cells[0]) == "" && len(spans) > 0 {
			add(strings.Trim(cells[1], " `"), spans[0][1])
		}
		for _, s := range spans {
			if m, path, ok := strings.Cut(s[1], " "); ok {
				path, _, _ = strings.Cut(path, " ")
				add(m, path)
			}
		}
	}
	return out
}

func TestContractRoutesAreDocumented(t *testing.T) {
	have, told := serverRoutes(t), documentedRoutes(t)
	for _, r := range slices.Sorted(maps.Keys(have)) {
		if !told[r] {
			t.Errorf("%s (%s) is not in docs/PROTOCOL.md", r, have[r])
		}
	}
	for _, r := range slices.Sorted(maps.Keys(told)) {
		if !(strings.Contains(r, " /api/") || strings.Contains(r, " /hooks/")) || exists(have, r) {
			continue
		}
		t.Errorf("docs/PROTOCOL.md names %s, but the server has no such route", r)
	}
	doc, err := os.ReadFile("../../../docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range eventTypes(t) {
		if !strings.Contains(string(doc), "`"+typ+"`") {
			t.Errorf("docs/PROTOCOL.md says nothing about the event %s", typ)
		}
	}
}

// exists reports whether route, maybe with a real id in it
// ("PUT /api/providers/elevenlabs"), is one of have.
func exists(have map[string]string, route string) bool {
	parts := strings.Split(route, "/")
	for r := range have {
		if slices.EqualFunc(strings.Split(r, "/"), parts, func(a, b string) bool { return a == b || a == "{}" }) {
			return true
		}
	}
	return false
}

// eventTypes are the types of events that the server names in its source.
func eventTypes(t *testing.T) []string {
	t.Helper()
	named := regexp.MustCompile(`(?m)^(?:const )?\s*(?:Type\w+|EventUpdated)\s*= "([a-z_.]+)"`)
	var out []string
	for file, src := range goSources(t) {
		switch filepath.Base(filepath.Dir(file)) {
		case "events", "channels", "mailaccounts", "apple":
			for _, m := range named.FindAllStringSubmatch(src, -1) {
				out = append(out, m[1])
			}
		}
	}
	if len(out) < 45 {
		t.Fatalf("found only %d events: does the pattern still fit the source?", len(out))
	}
	return out
}

// domainWords are the words of internal/domain that stand in answers. The
// constants of one block that begin with the same word (RiskLow, RiskHigh)
// are one group, under the name of the first one.
func domainWords(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	files, err := filepath.Glob("../domain/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			first := map[string]string{} // of a group, by its first word
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				for i, x := range v.Values {
					name := v.Names[i].Name
					if w, ok := wordOf(t, x); ok && ast.IsExported(name) {
						group := firstWord.FindString(name)
						if first[group] == "" {
							first[group] = name
						}
						out[first[group]] = append(out[first[group]], w)
					}
				}
			}
		}
	}
	return out
}

// wordOf is the text of a constant: "limit", or runtime.CauseLimit, which
// another package of the server names.
func wordOf(t *testing.T, x ast.Expr) (string, bool) {
	t.Helper()
	switch x := x.(type) {
	case *ast.BasicLit:
		w, err := strconv.Unquote(x.Value)
		return w, err == nil && x.Kind == token.STRING
	case *ast.SelectorExpr:
		files, err := filepath.Glob("../" + x.X.(*ast.Ident).Name + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		named := regexp.MustCompile(`(?m)^(?:const )?\s*` + x.Sel.Name + `\s*= "([^"]*)"`)
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if m := named.FindSubmatch(b); m != nil {
				return string(m[1]), true
			}
		}
	}
	return "", false
}

// socket adds the messages that only a connection gets: hello, pong, resync.
func (c *contract) socket(out map[string]any) {
	c.t.Helper()
	c.app.Hub.LastRestoreID = "backup"
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.srv.URL, "http")+"/api/ws?since=999999999&token="+c.token, nil)
	c.must(err)
	defer ws.CloseNow()
	c.must(ws.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)))
	for out["pong"] == nil {
		_, b, err := ws.Read(ctx)
		c.must(err)
		var m struct {
			Type string `json:"type"`
		}
		c.must(json.Unmarshal(b, &m))
		if out[m.Type] == nil {
			out[m.Type] = c.plain(b)
		}
	}
}
