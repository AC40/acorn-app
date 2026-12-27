package figures

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"acorn/internal/domain"
)

//go:embed prompt.txt
var system string

const (
	// MaxIdea is the most characters of a wish.
	MaxIdea = 300
	wanted  = 3
)

// ErrNone: the brain answered, but with nothing that can be shown.
var ErrNone = errors.New("the brain drew nothing that looks right")

// Ask puts one question to a brain.
type Ask func(ctx context.Context, system, prompt string) (string, error)

// Wish is what the user wants to see.
type Wish struct {
	Idea string
	// From is a shape to change, and Change what shall be different.
	From   *domain.AvatarFigure
	Change string
}

// sketch is a figure as the brain writes it: the tiles by name.
type sketch struct {
	Name  string `json:"name"`
	Tiles map[string]struct {
		X, Y, Angle *float64
		Flip        bool
	} `json:"tiles"`
	Order   []string            `json:"order"`
	Eyes    []domain.AvatarEye  `json:"eyes"`
	EyeSize float64             `json:"eyeSize"`
	Talk    []domain.AvatarMove `json:"talk"`
	Life    []domain.AvatarMove `json:"life"`
}

// Draw returns up to three shapes for the wish, all without faults. When there
// is none, the brain gets one more try and hears what was wrong.
func Draw(ctx context.Context, ask Ask, w Wish) ([]domain.AvatarFigure, error) {
	prompt := w.prompt()
	answer, err := ask(ctx, system, prompt)
	if err != nil {
		return nil, err
	}
	good, faults := read(answer, w.Idea)
	if len(good) > 0 {
		return good, nil
	}
	if answer, err = ask(ctx, system, prompt+"\n\nAn earlier try could not be used:\n"+strings.Join(faults, "\n")+"\nAvoid these faults."); err != nil {
		return nil, err
	}
	if good, _ = read(answer, w.Idea); len(good) == 0 {
		return nil, ErrNone
	}
	return good, nil
}

func (w Wish) prompt() string {
	idea, _ := json.Marshal(w.Idea)
	if w.From == nil {
		return fmt.Sprintf("The user wants: %s. Make %d candidates that differ clearly in view or construction, best first.", idea, wanted)
	}
	tiles := map[string]domain.AvatarTile{}
	for i, name := range domain.AvatarTiles {
		tiles[name] = w.From.Tiles[i]
	}
	now, _ := json.Marshal(map[string]any{"tiles": tiles, "order": w.From.Order, "eyes": w.From.Eyes, "eyeSize": w.From.EyeSize, "talk": w.From.Talk, "life": w.From.Life})
	var where strings.Builder
	at := placed(*w.From)
	for _, name := range domain.AvatarTiles {
		fmt.Fprintf(&where, "%s", name)
		for _, p := range at[name] {
			fmt.Fprintf(&where, " (%.2f, %.2f)", p.x, p.y)
		}
		where.WriteString("; ")
	}
	change, _ := json.Marshal(w.Change)
	return fmt.Sprintf("The user wanted: %s, and has this figure now:\n%s\n  corners that result: %s\n\nThe user wants this change: %s. Make %d candidates that keep the rest of the figure as it is and make the change in different ways, best first.",
		idea, now, where.String(), change, wanted)
}

// read takes the figures out of an answer: those that can be used, and what is
// wrong with the others.
func read(answer, idea string) (good []domain.AvatarFigure, faults []string) {
	list := candidates(answer)
	if len(list) == 0 {
		return nil, []string{"the answer was not the JSON that was asked for"}
	}
	for i, raw := range list {
		var s sketch
		if json.Unmarshal(raw, &s) != nil {
			faults = append(faults, fmt.Sprintf("candidate %d: not the JSON that was asked for", i+1))
			continue
		}
		f, err := s.figure(idea)
		if err != nil {
			faults = append(faults, fmt.Sprintf("candidate %d: %v", i+1, err))
			continue
		}
		mend(&f)
		if bad := Faults(f); len(bad) > 0 {
			faults = append(faults, fmt.Sprintf("candidate %d: %s", i+1, strings.Join(bad, "; ")))
			continue
		}
		if good = append(good, f); len(good) == wanted {
			break
		}
	}
	return good, faults
}

// candidates cuts an answer into the JSON of its figures. One slip, such as a
// brace too many after the tiles, must not cost the others.
func candidates(answer string) (out []json.RawMessage) {
	var whole struct {
		Candidates []json.RawMessage `json:"candidates"`
	}
	from, to := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if from < 0 || to < from {
		return nil
	}
	if json.Unmarshal([]byte(answer[from:to+1]), &whole) == nil {
		return whole.Candidates
	}
	starts := candidateStart.FindAllStringIndex(answer, -1)
	for i, at := range starts {
		end := len(answer)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		part := braceTooMany.ReplaceAllString(answer[at[0]:end], `}},"order"`)
		// Reads one value and leaves what follows it.
		var one json.RawMessage
		if json.NewDecoder(strings.NewReader(part)).Decode(&one) == nil {
			out = append(out, one)
		}
	}
	return out
}

var (
	candidateStart = regexp.MustCompile(`\{\s*"(idea|name)"\s*:`)
	braceTooMany   = regexp.MustCompile(`\}\s*\}\s*\}\s*,\s*"order"`)
)

func (s sketch) figure(idea string) (domain.AvatarFigure, error) {
	f := domain.AvatarFigure{Name: domain.Truncate(strings.Join(strings.Fields(idea), " "), 39), Order: s.Order, Eyes: s.Eyes, EyeSize: s.EyeSize}
	for _, name := range domain.AvatarTiles {
		t, ok := s.Tiles[name]
		if !ok || t.X == nil || t.Y == nil || t.Angle == nil {
			return f, fmt.Errorf("tile %s has no place", name)
		}
		f.Tiles = append(f.Tiles, domain.AvatarTile{X: fine(*t.X), Y: fine(*t.Y), Angle: fine(math.Mod(*t.Angle, 360)), Flip: t.Flip})
	}
	if f.EyeSize == 0 {
		f.EyeSize = 1
	}
	f.EyeSize = max(0.8, min(1.3, f.EyeSize))
	f.Talk, f.Life = gentle(s.Talk, 0.3, 16, 0), gentle(s.Life, 0.15, 12, 4)
	return f, f.Check()
}

// gentle makes motions small. A shape is not lost over a wild one.
func gentle(moves []domain.AvatarMove, far, turn, speed float64) (out []domain.AvatarMove) {
	within := func(v, most float64) float64 { return fine(max(-most, min(most, v))) }
	for _, m := range moves {
		if _, ok := corners[m.Tile]; !ok || len(out) == len(domain.AvatarTiles) {
			continue
		}
		m.X, m.Y, m.Turn = within(m.X, far), within(m.Y, far), within(m.Turn, turn)
		if speed > 0 {
			m.Speed = max(1, min(speed, m.Speed))
		} else {
			m.Speed = 0
		}
		out = append(out, m)
	}
	return out
}

// fine rounds to what can be seen.
func fine(v float64) float64 { return math.Round(v*1000) / 1000 }
