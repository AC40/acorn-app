package domain

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"math"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"
)

type Avatar struct {
	Emoji   *string       `json:"emoji"`
	Colors  []string      `json:"colors"`
	Seed    int64         `json:"seed"`
	Shape   string        `json:"shape,omitempty"`
	Figure  *AvatarFigure `json:"figure,omitempty"`
	Picture string        `json:"picture,omitempty"`
}

var AvatarShapes = []string{"fox", "owl", "cat", "rabbit", "dog", "fish", "whale", "bird",
	"rocket", "boat", "house", "acorn", "mug", "scholar", "crown", "gem"}

var AvatarChoices = slices.DeleteFunc(slices.Clone(AvatarShapes), func(s string) bool { return s == "boat" })

var AvatarTiles = []string{"a", "b", "c", "d", "e", "square", "slant", "f", "g"}

const classicTiles = 7

type AvatarFigure struct {
	Name    string       `json:"name"`
	Tiles   []AvatarTile `json:"tiles"`
	Order   []string     `json:"order"`
	Eyes    []AvatarEye  `json:"eyes"`
	EyeSize float64      `json:"eyeSize"`
	Talk    []AvatarMove `json:"talk,omitempty"`
	Life    []AvatarMove `json:"life,omitempty"`
}

type AvatarTile struct {
	X     float64  `json:"x"`
	Y     float64  `json:"y"`
	Angle float64  `json:"angle"`
	Flip  bool     `json:"flip,omitempty"`
	Size  float64  `json:"size,omitempty"`
	Tone  *float64 `json:"tone,omitempty"`
}

type AvatarEye struct {
	Tile string  `json:"tile"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type AvatarMove struct {
	Tile  string  `json:"tile"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Turn  float64 `json:"turn"`
	Speed float64 `json:"speed,omitempty"`
}

const (
	maxAvatarPicture = 60 << 10
	maxAvatarSide    = 512
	maxFigureName    = 40
)

func (a Avatar) Check() error {
	if a.Figure != nil {
		if err := a.Figure.Check(); err != nil {
			return fmt.Errorf("the shape of the avatar is not valid: %w", err)
		}
	}
	if a.Picture == "" {
		return nil
	}
	if base64.StdEncoding.DecodedLen(len(a.Picture)) > maxAvatarPicture+2 {
		return fmt.Errorf("the picture of the avatar is too large: at most %d KB", maxAvatarPicture>>10)
	}
	b, err := base64.StdEncoding.DecodeString(a.Picture)
	if err != nil {
		return errors.New("the picture of the avatar is not valid base64")
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return errors.New("the picture of the avatar is not a JPEG")
	}
	if c.Width != c.Height || c.Width > maxAvatarSide {
		return fmt.Errorf("the picture of the avatar must be square, at most %d pixels wide", maxAvatarSide)
	}
	return nil
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func AvatarTheme(hex string) []string {
	if !hexColor.MatchString(hex) {
		return nil
	}
	v, _ := strconv.ParseUint(hex[1:], 16, 32)
	picked := rgb{float64(v>>16) / 255, float64(v>>8&255) / 255, float64(v&255) / 255}
	deep, white := rgb{0.12, 0.08, 0.09}, rgb{1, 1, 1}
	light := 0.3*picked[0] + 0.59*picked[1] + 0.11*picked[2]
	middle := picked
	if light > 0.72 {
		middle = picked.mixed(deep, light-0.72)
	} else if light < 0.4 {
		middle = picked.mixed(white, (0.55-light)*0.9)
	}
	dark := middle.mixed(deep, 0.36)
	for i := range dark {
		dark[i] += (picked[i] - light) * 0.18
	}
	return []string{middle.hex(), dark.hex(), middle.mixed(white, 0.58).hex()}
}

type rgb [3]float64

func (c rgb) mixed(o rgb, part float64) rgb {
	for i := range c {
		c[i] += (o[i] - c[i]) * part
	}
	return c
}

func (c rgb) hex() string {
	part := func(v float64) int { return int(math.Round(max(0, min(1, v)) * 255)) }
	return fmt.Sprintf("#%02X%02X%02X", part(c[0]), part(c[1]), part(c[2]))
}

func (f *AvatarFigure) Check() error {
	in := func(most float64, vs ...float64) bool {
		return !slices.ContainsFunc(vs, func(v float64) bool { return math.IsNaN(v) || math.Abs(v) > most })
	}
	order := slices.Sorted(slices.Values(f.Order))
	switch {
	case utf8.RuneCountInString(f.Name) > maxFigureName:
		return errors.New("its name is too long")
	case len(f.Tiles) != classicTiles && len(f.Tiles) != len(AvatarTiles):
		return errors.New("it needs seven or nine tiles")
	case len(f.Tiles) == classicTiles && !slices.Equal(order, slices.Sorted(slices.Values(AvatarTiles[:classicTiles]))):
		return errors.New("its order must name each tile once")
	case len(order) == 0 || len(slices.Compact(order)) != len(f.Order) || slices.ContainsFunc(f.Order, func(t string) bool { return !slices.Contains(AvatarTiles, t) }):
		return errors.New("its order must name each tile that shows once")
	case len(f.Eyes) < 1 || len(f.Eyes) > 2:
		return errors.New("it needs one or two eyes")
	case f.EyeSize < 0.5 || f.EyeSize > 2:
		return errors.New("the size of its eyes must be from 0.5 to 2")
	case len(f.Talk) > len(AvatarTiles) || len(f.Life) > len(AvatarTiles):
		return errors.New("it has too many motions")
	}
	for i, t := range f.Tiles {
		if !in(5, t.X, t.Y) || !in(720, t.Angle) {
			return fmt.Errorf("tile %s is out of reach", AvatarTiles[i])
		}
		if t.Size != 0 && !(t.Size >= 0.5 && t.Size <= 1.5) {
			return fmt.Errorf("the size of tile %s must be from 0.5 to 1.5", AvatarTiles[i])
		}
		if t.Tone != nil && !(*t.Tone >= 0 && *t.Tone <= 9) {
			return fmt.Errorf("the tone of tile %s must be from 0 to 9", AvatarTiles[i])
		}
	}
	for _, e := range f.Eyes {
		if !slices.Contains(f.Order, e.Tile) || !in(5, e.X, e.Y) {
			return errors.New("an eye is not on a tile")
		}
	}
	for _, m := range slices.Concat(f.Talk, f.Life) {
		if !slices.Contains(f.Order, m.Tile) || !in(1, m.X, m.Y) || !in(45, m.Turn) || !in(12, m.Speed) {
			return errors.New("one of its motions is too large")
		}
	}
	return nil
}
