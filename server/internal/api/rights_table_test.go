package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"
)

// A new event says who may see it before it can go out to limited devices.
func TestEveryEventHasRights(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../events/bus.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	ast.Inspect(f, func(n ast.Node) bool {
		v, ok := n.(*ast.ValueSpec)
		if !ok || len(v.Values) != 1 {
			return true
		}
		if lit, ok := v.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			typ, _ := strconv.Unquote(lit.Value)
			found++
			if !eventRights[typ].Valid() {
				t.Errorf("events.%s (%s) is missing in eventRights", v.Names[0].Name, typ)
			}
		}
		return true
	})
	if found < 40 {
		t.Fatalf("only %d events found: the test reads the wrong place", found)
	}
}

func TestRouteTable(t *testing.T) {
	seen := map[string]bool{}
	for rights, patterns := range routeRights {
		if !rights.Valid() {
			t.Errorf("unknown rights %q", rights)
		}
		for _, p := range patterns {
			if seen[p] {
				t.Errorf("%s stands in the table twice", p)
			}
			seen[p] = true
		}
	}
}

// UnsortedRoutes are the device routes that are missing in the table.
func (s *Server) UnsortedRoutes() []string {
	return slices.DeleteFunc(slices.Clone(s.forDevices), func(p string) bool { return rightsOf[p] != "" })
}

// RoutesNobodyHas are routes of the table that the server does not have. They
// are typing mistakes: the real route would silently need every right.
func (s *Server) RoutesNobodyHas() []string {
	var out []string
	for p := range rightsOf {
		if !slices.Contains(s.forDevices, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}
