package domain

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"math"
	"slices"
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

var AvatarTiles = []string{"a", "b", "c", "d", "e", "square", "slant"}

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
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Angle float64 `json:"angle"`
	Flip  bool    `json:"flip,omitempty"`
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

func (f *AvatarFigure) Check() error {
	in := func(most float64, vs ...float64) bool {
		return !slices.ContainsFunc(vs, func(v float64) bool { return math.IsNaN(v) || math.Abs(v) > most })
	}
	switch {
	case utf8.RuneCountInString(f.Name) > maxFigureName:
		return errors.New("its name is too long")
	case len(f.Tiles) != len(AvatarTiles):
		return errors.New("it needs seven tiles")
	case !slices.Equal(slices.Sorted(slices.Values(f.Order)), slices.Sorted(slices.Values(AvatarTiles))):
		return errors.New("its order must name each tile once")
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
	}
	for _, e := range f.Eyes {
		if !slices.Contains(AvatarTiles, e.Tile) || !in(5, e.X, e.Y) {
			return errors.New("an eye is not on a tile")
		}
	}
	for _, m := range slices.Concat(f.Talk, f.Life) {
		if !slices.Contains(AvatarTiles, m.Tile) || !in(1, m.X, m.Y) || !in(45, m.Turn) || !in(12, m.Speed) {
			return errors.New("one of its motions is too large")
		}
	}
	return nil
}
