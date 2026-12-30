package figures

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
)

//go:embed prompt.txt
var rules string

const (
	MaxIdea = 300
	wanted  = 3

	patience = 3 * time.Second
)

var ErrNone = errors.New("the brain drew nothing that looks right")

type Ask func(ctx context.Context, system, prompt string) (string, error)

type Wish struct {
	Idea   string
	Again  bool
	From   *domain.AvatarFigure
	Change string
}

var lovedExamples = []string{"rocket", "house", "lollipop", "whale", "mushroom", "magnifying glass", "trophy", "headphones", "cat", "camera", "sailboat", "crystal ball",
	"apple", "hamburger", "bottle", "truck", "laptop", "speaker", "rose", "penguin", "bee", "unicorn", "boot", "axe"}

var system = sync.OnceValue(func() string {
	var examples, names strings.Builder
	for _, name := range lovedExamples {
		r, _ := readyFor(name)
		examples.WriteString(r.line())
	}
	for _, r := range library() {
		if len(r.Names[0]) > 1 {
			names.WriteString(r.Names[0] + ", ")
		}
	}
	return strings.NewReplacer("{{examples}}\n", examples.String(), "{{names}}", names.String()+"every letter and digit").Replace(rules)
})

func (r ready) line() string { return r.Names[0] + ": " + r.design.String() + "\n" }

func (d design) String() string {
	b, _ := json.Marshal(d)
	return string(b)
}

func Draw(ctx context.Context, ask Ask, w Wish) ([]domain.AvatarFigure, error) {
	words := spoken(w.Idea)
	if w.From == nil && !w.Again {
		var out []domain.AvatarFigure
		for _, r := range find(words) {
			if f, err := r.figure(w.Idea); err == nil {
				out = append(out, f)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	shapes, err := drawn(ctx, ask, w.Idea, w.prompts(words))
	if len(shapes) > 0 {
		return shapes, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, ErrNone
}

var (
	drawWays = []string{
		"Its most typical view, as on a road sign, with few large tiles.",
		"The one feature that nothing else has, very large.",
		"Another view or construction than most people would choose first, still clear at once.",
	}
	changeWays = []string{
		"Make exactly this change and keep every other tile where it is.",
		"Make this change very clearly, and move or swap other tiles where it helps.",
	}
)

func (w Wish) prompts(words []string) (out []string) {
	idea, _ := json.Marshal(w.Idea)
	if w.From != nil {
		change, _ := json.Marshal(w.Change)
		for _, way := range changeWays {
			out = append(out, fmt.Sprintf("The user wanted %s and has this shape now:\n%s\n\nThe user wants this change: %s. %s", idea, written(*w.From), change, way))
		}
		return out
	}
	var help strings.Builder
	if seen := find(words); len(seen) > 0 {
		help.WriteString("\n\nThe user has seen this and wants something else:\n")
		for _, r := range seen {
			help.WriteString(r.line())
		}
	} else if parts := near(words); len(parts) > 0 {
		help.WriteString("\n\nReady shapes that may help. Change them or take over parts:\n")
		for _, r := range parts {
			help.WriteString(r.line())
		}
	}
	for _, way := range drawWays {
		out = append(out, fmt.Sprintf("The user wants: %s. %s%s", idea, way, help.String()))
	}
	return out
}

func drawn(ctx context.Context, ask Ask, idea string, prompts []string) (out []domain.AvatarFigure, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		at    int
		shape domain.AvatarFigure
		err   error
	}
	answers := make(chan answer, len(prompts))
	for i, prompt := range prompts {
		go func() {
			shape, err := one(ctx, ask, idea, prompt)
			answers <- answer{i, shape, err}
		}()
	}
	good := make([]*domain.AvatarFigure, len(prompts))
	var late <-chan time.Time
	for left := len(prompts); left > 0; left-- {
		select {
		case <-late:
			left = 0
		case a := <-answers:
			if a.err != nil {
				if !errors.Is(a.err, ErrNone) {
					err = a.err
				}
			} else {
				good[a.at] = &a.shape
				late = time.After(patience)
			}
		}
	}
	for _, g := range good {
		if g != nil && !slices.ContainsFunc(out, func(o domain.AvatarFigure) bool { return slices.Equal(written(o).Tiles, written(*g).Tiles) }) {
			out = append(out, *g)
		}
	}
	return out, err
}

func one(ctx context.Context, ask Ask, idea, prompt string) (f domain.AvatarFigure, err error) {
	fault := ""
	for range 2 {
		answer, err := ask(ctx, system(), prompt+fault)
		if err != nil {
			return f, err
		}
		if f, err = read(answer, idea); err == nil {
			return f, nil
		}
		fault = "\n\nAn earlier try could not be used: " + err.Error() + ". Avoid this fault."
	}
	return f, ErrNone
}

func read(answer, idea string) (f domain.AvatarFigure, err error) {
	var c struct {
		Ready string `json:"ready"`
		design
	}
	from := strings.Index(answer, "{")
	if from < 0 || json.NewDecoder(strings.NewReader(answer[from:])).Decode(&c) != nil {
		return f, errors.New("the answer was not the JSON that was asked for")
	}
	if r, ok := readyFor(c.Ready); ok {
		c.design = r.design
	}
	return c.figure(idea)
}
