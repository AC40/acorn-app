package figures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/domain"
)

const swan = `{"feature":"long neck","tiles":["middle 1.6 0.2 up-right 4","half 0.3 -0.6 down 7 1.3","slant -0.9 0.3 right 8","square -1 1.2 up 8","small -1.9 1.2 left 1"],"eyes":[[-0.95,1.25]],"eyeSize":0.9}`

func answer(shape string) string { return "Here you are:\n```json\n" + shape + "\n```" }

func noBrain(context.Context, string, string) (string, error) {
	return "", errors.New("the brain was asked")
}

func brain(t *testing.T, reply func(prompt string) string) (Ask, func() []string) {
	var mu sync.Mutex
	var asked []string
	return func(_ context.Context, sys, prompt string) (string, error) {
			if sys != system() {
				t.Error("the rules are missing")
			}
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, prompt)
			return reply(prompt), nil
		}, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(asked)
		}
}

func TestTheAppsDrawTheGeometryThatIsCheckedHere(t *testing.T) {
	const drawing = "../../../apple/AcornModules/Sources/AcornTangram/"
	for file, parts := range map[string][]string{
		"TangramShapes.swift": {
			fmt.Sprintf("radius = max(%v, (high.x - low.x) / 2 + %v, (high.y - low.y) / 2 + %v)", frameLeast, frameSides, frameEnds),
			"let r = 2.0.squareRoot()",
			"[[0, 0], [leg, 0], [0, leg]]",
			"[triangle(2), triangle(2), triangle(r), triangle(1), triangle(1),",
			"[[0, 0], [1, 0], [1, 1], [0, 1]], [[0, 0], [r, 0], [r * 1.5, r / 2], [r / 2, r / 2]], half, half]",
			fmt.Sprintf("let halfSteps = %d", halfSteps),
			"case a, b, c, d, e, square, slant, f, g",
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

func TestEveryReadyShapeIsWholeAndHasItsOwnName(t *testing.T) {
	names := map[string]bool{}
	for _, r := range library() {
		name := r.Names[0]
		if names[name] {
			t.Errorf("%s is there twice", name)
		}
		names[name] = true
		f, err := r.figure(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		again, err := written(f).figure(name)
		if err != nil || !slices.Equal(written(again).Tiles, written(f).Tiles) {
			t.Errorf("%s changes when it is written down: %v\n%v\n%v", name, err, written(f), written(again))
		}
	}
	for _, name := range lovedExamples {
		if !names[name] {
			t.Errorf("the example %s is not a ready shape", name)
		}
	}
	if len(names) < 340 || strings.Contains(system(), "{{") {
		t.Errorf("%d ready shapes", len(names))
	}
}

func TestKnownThingsNeedNoBrain(t *testing.T) {
	for idea, want := range map[string]string{"egg": "egg", "an EGG!": "egg", "Ein Ei": "egg", "the capital letter C": "C", "c": "C", "Buchstabe Ä": "", "rockets": "rocket", "Raketen": "rocket",
		"magnifying glass": "magnifying glass", "Lupe": "magnifying glass", "7": "7", "?": "question mark", "a dragon with a hat": ""} {
		got, err := Draw(t.Context(), noBrain, Wish{Idea: idea})
		if want == "" {
			if err == nil {
				t.Errorf("%q gave %v", idea, written(got[0]))
			}
			continue
		}
		r, _ := readyFor(want)
		f, _ := r.figure(want)
		if err != nil || !slices.Equal(written(got[0]).Tiles, written(f).Tiles) || got[0].Name != idea {
			t.Errorf("%q is not %s: %v", idea, want, err)
		}
	}
	if got, err := Draw(t.Context(), noBrain, Wish{Idea: "Birne"}); err != nil || len(got) != 2 {
		t.Errorf("Birne is a pear and a light bulb: %d, %v", len(got), err)
	}
}

func TestATileIsLaidWhereItsWordsSay(t *testing.T) {
	for line, want := range map[string][]point{
		"big 0 1 up 5":            {{0, 1}, {-1.414, -0.414}, {1.414, -0.414}},
		"small 1 2 up-left 5":     {{1, 2}, {1, 1}, {2, 2}},
		"middle 0 0 right 5":      {{0, 0}, {-1, 1}, {-1, -1}},
		"square 1 1 up 5":         {{0.5, 0.5}, {1.5, 0.5}, {1.5, 1.5}, {0.5, 1.5}},
		"square 0 0 up-right 5":   {{0.707, 0}, {-0.707, 0}, {0, 0.707}, {0, -0.707}},
		"slant 0 0 up 5":          {{-1.061, -0.354}, {0.354, -0.354}, {1.061, 0.354}, {-0.354, 0.354}},
		"slant 0 0 up 5 mirror":   {{1.061, -0.354}, {-0.354, -0.354}, {-1.061, 0.354}, {0.354, 0.354}},
		"slant 0 0 right 5":       {{-0.354, 1.061}, {-0.354, -0.354}, {0.354, -1.061}, {0.354, 0.354}},
		"half 1 0 up 5 1.2":       {{-0.2, 0}, {2.2, 0}, {1, 1.2}},
		"half 0 0 down-left 5 .6": {{-0.424, 0.424}, {0.424, -0.424}, {-0.424, -0.424}},
	} {
		kind, at, err := tile(line)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !slices.ContainsFunc(corners[kinds[kind][0]], func(q point) bool { p := turned(q, at); return math.Hypot(p.x-w.x, p.y-w.y) < 0.002 }) {
				t.Errorf("%s has no corner at %v", line, w)
			}
		}
	}
}

func TestDraw(t *testing.T) {
	ask, asked := brain(t, func(prompt string) string {
		switch {
		case strings.Contains(prompt, "earlier try"):
			return answer(`{"ready":"Duck"}`)
		case strings.Contains(prompt, drawWays[0]):
			return "I cannot draw."
		}
		return answer(swan)
	})
	got, err := Draw(t.Context(), ask, Wish{Idea: `a "swan" on a sailboat`})
	all := strings.Join(asked(), "\n")
	if err != nil || len(got) != 2 || len(asked()) != 4 || !strings.Contains(all, `"a \"swan\" on a sailboat"`) || !strings.Contains(all, "\nsailboat: {") || !strings.Contains(all, "not the JSON") {
		t.Fatalf("%d shapes, %v, asked %s", len(got), err, all)
	}
	swanNow := got[1]
	ask, _ = brain(t, func(string) string { return "no" })
	if _, err := Draw(t.Context(), ask, Wish{Idea: "xyz"}); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	ask, asked = brain(t, func(string) string { return answer(swan) })
	if got, err := Draw(t.Context(), ask, Wish{Idea: "egg", From: &swanNow, Change: "bigger beak"}); err != nil || len(got) != 1 || !strings.Contains(asked()[0], "bigger beak") || !strings.Contains(asked()[0], `"small -1.9 1.2 left 1"`) {
		t.Fatal(err, asked())
	}
	ask, asked = brain(t, func(string) string { return answer(swan) })
	if _, err := Draw(t.Context(), ask, Wish{Idea: "egg", Again: true}); err != nil || !strings.Contains(asked()[0], "has seen this") || !strings.Contains(asked()[0], "\negg: {") {
		t.Fatal(err, asked())
	}
}

func TestASlowAnswerDoesNotHoldBackTheShapesThatAreReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		got, err := Draw(t.Context(), func(ctx context.Context, _, prompt string) (string, error) {
			if strings.Contains(prompt, drawWays[0]) {
				<-ctx.Done()
				return "", ctx.Err()
			}
			time.Sleep(5 * time.Second)
			return answer(swan), nil
		}, Wish{Idea: "swan lake"})
		if took := time.Since(start); err != nil || len(got) != 1 || took != 5*time.Second+patience {
			t.Fatal(len(got), err, took)
		}
	})
}

func TestABrainThatFailsSaysSo(t *testing.T) {
	broken := errors.New("no such model")
	if _, err := Draw(t.Context(), func(context.Context, string, string) (string, error) { return "", broken }, Wish{Idea: "xyz"}); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}

func TestTheOldSevenTilesCanBeChanged(t *testing.T) {
	old := domain.AvatarFigure{Order: []string{"slant", "square", "d", "e", "a", "b", "c"}, Eyes: []domain.AvatarEye{{Tile: "a", X: -0.72, Y: 0.38}}, EyeSize: 1,
		Tiles: []domain.AvatarTile{{Y: 0.95, Angle: 180}, {Y: 0.95, Angle: 270}, {Y: -1.12, Angle: 45}, {X: -2, Y: 0.9}, {X: 2, Y: 0.9, Angle: 90}, {Y: 0.25, Angle: 45}, {X: 0.55, Y: -1.05, Angle: 20, Flip: true}}}
	if d := written(old); len(d.Tiles) != 7 || d.Tiles[4] != "big 0 0.95 up-right 4.5" || d.Tiles[5] != "big 0 0.95 up-left 1.5" {
		t.Fatal(d)
	}
}

func TestFaults(t *testing.T) {
	for old, c := range map[string]struct{ new, want string }{
		`"square -1 1.2 up 8"`:       {`"slant 0 0 up 8"`, "more than 1 of the tile slant"},
		`"small -1.9 1.2 left 1"`:    {`"beak -1.9 1.2 left 1"`, "does not say"},
		`"slant -0.9 0.3 right 8"`:   {`"slant -0.9 0.3 sideways 8"`, "does not say"},
		`"middle 1.6 0.2 up-right 4`: {`"middle 16 -9 up-right 4`, "out of reach"},
		`[-0.95,1.25]`:               {`[3,3]`, "the eyes are not on a tile"},
		`[[-0.95,1.25]]`:             {`[]`, "no eyes"},
	} {
		if !strings.Contains(swan, old) {
			t.Fatalf("the swan has no %s", old)
		}
		if _, err := read(answer(strings.Replace(swan, old, c.new, 1)), "swan"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("want %q, got %v", c.want, err)
		}
	}
}

func TestEyesLieWhollyOnOneTileThatNothingCovers(t *testing.T) {
	var d design
	if err := json.Unmarshal([]byte(`{"tiles":["big -1 1 up-left 5","big 1 -1 down-right 6","square 0 0.9 up 2"],"eyes":[[-0.5,0.3],[0.5,0.3]],"eyeSize":1}`), &d); err != nil {
		t.Fatal(err)
	}
	f, err := d.figure("gift")
	if err != nil {
		t.Fatal(err)
	}
	at := placed(f)
	for _, e := range f.Eyes {
		p, need := point{e.X, e.Y}, eyeRadius*frame(at)*f.EyeSize
		if !inside(at[e.Tile], p) || toEdge(at[e.Tile], p) < need || e.Tile != "square" && distance(at["square"], p) < need {
			t.Errorf("the eye at %v on %s is cut", p, e.Tile)
		}
	}
	if len(f.Eyes) != 2 || f.Eyes[0].Y != f.Eyes[1].Y {
		t.Error(f.Eyes)
	}
}
