package figures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func examples(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^(\w+): (\{"name".*\})$`).FindAllStringSubmatch(system, -1) {
		out[m[1]] = m[2]
	}
	if len(out) != 7 {
		t.Fatalf("found %d examples in the prompt", len(out))
	}
	return out
}

func answer(candidates ...string) string {
	return "Here you are:\n```json\n{\"candidates\":[" + strings.Join(candidates, ",") + "]}\n```"
}

func TestTheAppsDrawTheGeometryThatIsCheckedHere(t *testing.T) {
	const drawing = "../../../apple/AcornModules/Sources/AcornTangram/"
	for file, parts := range map[string][]string{
		"TangramShapes.swift": {
			fmt.Sprintf("radius = max(%v, (high.x - low.x) / 2 + %v, (high.y - low.y) / 2 + %v)", frameLeast, frameSides, frameEnds),
			"let r = 2.0.squareRoot()",
			"[[0, 0], [leg, 0], [0, leg]]",
			"[triangle(2), triangle(2), triangle(r), triangle(1), triangle(1),",
			"[[0, 0], [1, 0], [1, 1], [0, 1]], [[0, 0], [r, 0], [r * 1.5, r / 2], [r / 2, r / 2]]]",
		},
		"TangramDrawing.swift": {fmt.Sprintf("size: side / 2 * %v * ", eyeRadius)},
	} {
		b, err := os.ReadFile(drawing + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range parts {
			if !strings.Contains(string(b), part) {
				t.Errorf("%s has no %q: change the figures of the server and the apps together", file, part)
			}
		}
	}
}

func TestTheExamplesHaveNoFaults(t *testing.T) {
	for name, raw := range examples(t) {
		good, faults := read(answer(raw), "My  "+name)
		if len(good) != 1 || good[0].Name != "My "+name {
			t.Errorf("%s: %v", name, faults)
		}
	}
}

func TestFaults(t *testing.T) {
	fox := examples(t)["fox"]
	for _, c := range []struct{ old, new, want string }{
		{`"slant":{"x":0.55,"y":-1.05`, `"slant":{"x":2.9,"y":-2.9`, "float apart from tile a: slant"},
		{`"slant":{"x":0.55,"y":-1.05`, `"slant":{"x":30,"y":-1.05`, "tile slant is out of reach"},
		{`"slant":{"x":0.55,"y":-1.05,"angle":20}`, `"slant":{"x":0.55}`, "tile slant has no place"},
		{`{"tile":"a","x":-0.72,"y":0.38}`, `{"tile":"a","x":1.72,"y":0.38}`, "eye 1 is not on tile a"},
		{`{"tile":"b","x":0.72,"y":0.38}`, `{"tile":"c","x":0,"y":2.9}`, "eye 2 is not on tile c"},
		{`"order":["slant",`, `"order":["a",`, "name each tile once"},
	} {
		if !strings.Contains(fox, c.old) {
			t.Fatalf("the fox has no %s", c.old)
		}
		good, faults := read(answer(strings.Replace(fox, c.old, c.new, 1)), "fox")
		if len(good) != 0 || !strings.Contains(strings.Join(faults, "\n"), c.want) {
			t.Errorf("want %q, got %d shapes and %v", c.want, len(good), faults)
		}
	}
}

func TestDraw(t *testing.T) {
	ex := examples(t)
	var asked []string
	replies := []string{"I cannot draw.", answer(ex["fox"], `{"tiles":5}`, ex["rabbit"], ex["whale"], ex["bird"])}
	ask := func(_ context.Context, sys, prompt string) (string, error) {
		if sys != system {
			t.Error("the rules are missing")
		}
		asked = append(asked, prompt)
		return replies[len(asked)-1], nil
	}
	got, err := Draw(t.Context(), ask, Wish{Idea: `a "fox"`})
	if err != nil || len(got) != 3 || len(asked) != 2 || !strings.Contains(asked[0], `"a \"fox\""`) || !strings.Contains(asked[1], "not the JSON") {
		t.Fatalf("%d shapes, %v, asked %q", len(got), err, asked)
	}

	asked, replies = nil, []string{"no", "no"}
	if _, err := Draw(t.Context(), ask, Wish{Idea: "x"}); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}

	asked, replies = nil, []string{answer(ex["fox"])}
	if _, err := Draw(t.Context(), ask, Wish{Idea: "fox", From: &got[0], Change: "bigger ears"}); err != nil || !strings.Contains(asked[0], "bigger ears") || !strings.Contains(asked[0], `"slant":{"x":0.55`) {
		t.Fatal(err, asked)
	}
}

func TestAnEyeThatIsCutIsMoved(t *testing.T) {
	good, faults := read(answer(strings.Replace(examples(t)["fox"], `{"tile":"a","x":-0.72,"y":0.38}`, `{"tile":"a","x":-0.72,"y":0.9}`, 1)), "fox")
	if len(good) != 1 || good[0].Eyes[0].Y > 0.75 || good[0].Eyes[0].Y < 0.5 || good[0].Eyes[1].Y != 0.38 {
		t.Fatal(good, faults)
	}
}

func TestSmallSlipsAreMended(t *testing.T) {
	fox := examples(t)["fox"]
	for name, c := range map[string]struct {
		old, new string
		ok       func(domain.AvatarFigure) bool
	}{
		"a tile that floats comes back": {`"slant":{"x":0.55,"y":-1.05`, `"slant":{"x":1.2,"y":-1.5`, func(f domain.AvatarFigure) bool {
			at := placed(f)
			return f.Tiles[6].X < 1.2 && min(gap(at["slant"], at["b"]), gap(at["slant"], at["c"])) < 0.01
		}},
		"an eye that names the wrong tile": {`{"tile":"b","x":0.72,"y":0.38}`, `{"tile":"c","x":0.72,"y":0.38}`, func(f domain.AvatarFigure) bool {
			return len(f.Eyes) == 2 && f.Eyes[1].Tile == "b"
		}},
		"two eyes in one place": {`{"tile":"b","x":0.72,"y":0.38}`, `{"tile":"a","x":-0.7,"y":0.38}`, func(f domain.AvatarFigure) bool {
			return len(f.Eyes) == 1
		}},
	} {
		if !strings.Contains(fox, c.old) {
			t.Fatalf("the fox has no %s", c.old)
		}
		good, faults := read(answer(strings.Replace(fox, c.old, c.new, 1)), "fox")
		if len(good) != 1 || !c.ok(good[0]) {
			t.Errorf("%s: %v %v", name, good, faults)
		}
	}
}

func TestTheLowerSideOfATileCoversAnEye(t *testing.T) {
	front := []point{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
	if got := distance(front, point{0.5, -0.1}); got != -1 {
		t.Error("just below:", got)
	}
	if got := distance(front, point{0.5, 1.1}); got < 0.09 {
		t.Error("just above:", got)
	}
}

func TestOneSlipDoesNotCostTheOthers(t *testing.T) {
	ex := examples(t)
	extra := strings.Replace(ex["fox"], `}},"order"`, `}}},"order"`, 1)
	if extra == ex["fox"] {
		t.Fatal("no slip")
	}
	for want, list := range map[int][]string{2: {extra, ex["bird"]}, 1: {strings.Replace(ex["fox"], `"order":[`, `"order":[[`, 1), ex["bird"]}} {
		if good, faults := read(answer(list...), "x"); len(good) != want {
			t.Errorf("want %d, got %d: %v", want, len(good), faults)
		}
	}
}

func TestWildMotionsBecomeSmall(t *testing.T) {
	var s sketch
	if err := json.Unmarshal([]byte(strings.Replace(examples(t)["fox"], `"talk":[`, `"talk":[{"tile":"mouth","x":1,"y":1,"turn":1},{"tile":"d","x":9,"y":-9,"turn":900},`, 1)), &s); err != nil {
		t.Fatal(err)
	}
	f, err := s.figure("fox")
	if err != nil || len(f.Talk) != 2 || f.Talk[0] != (domain.AvatarMove{Tile: "d", X: 0.3, Y: -0.3, Turn: 16}) {
		t.Fatal(err, f.Talk)
	}
}
