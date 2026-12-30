package figures

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"acorn/internal/domain"
)

type design struct {
	Tiles   []string     `json:"tiles"`
	Eyes    [][2]float64 `json:"eyes"`
	EyeSize float64      `json:"eyeSize"`
}

var directions = []string{"right", "up-right", "up", "up-left", "left", "down-left", "down", "down-right"}

var kinds = map[string][]string{"big": {"a", "b"}, "middle": {"c"}, "small": {"d", "e"}, "square": {"square"}, "slant": {"slant"}, "half": {"f", "g"}}

const (
	leastHalf = 0.6
	mostHalf  = 1.35
	reach     = 4.5
)

var middles = map[string]point{"square": {0.5, 0.5}, "slant": {0.75 * math.Sqrt2, 0.25 * math.Sqrt2}}

func ahead(kind string, mirror bool) float64 {
	switch {
	case kind == "square":
		return 90
	case kind == "slant" && mirror:
		return 270
	case kind == "slant" || kind == "half":
		return 90
	}
	return 225
}

func (d design) figure(idea string) (domain.AvatarFigure, error) {
	f := domain.AvatarFigure{Name: domain.Truncate(strings.Join(strings.Fields(idea), " "), 39), Tiles: make([]domain.AvatarTile, len(domain.AvatarTiles)), EyeSize: max(0.6, min(1.3, d.EyeSize))}
	for i := range f.Tiles {
		f.Tiles[i].Tone = domain.Ptr(5.0)
	}
	if d.EyeSize == 0 {
		f.EyeSize = 1
	}
	for _, line := range d.Tiles {
		kind, t, err := tile(line)
		if err != nil {
			return f, err
		}
		free := slices.IndexFunc(kinds[kind], func(name string) bool { return !slices.Contains(f.Order, name) })
		if free < 0 {
			return f, fmt.Errorf("more than %d of the tile %s", len(kinds[kind]), kind)
		}
		name := kinds[kind][free]
		f.Order = append(f.Order, name)
		f.Tiles[slices.Index(domain.AvatarTiles, name)] = t
	}
	for _, e := range d.Eyes[:min(2, len(d.Eyes))] {
		f.Eyes = append(f.Eyes, domain.AvatarEye{X: e[0], Y: e[1]})
	}
	if len(f.Eyes) == 0 || len(f.Order) == 0 {
		return f, errors.New("no eyes or no tiles")
	}
	if !settleEyes(&f) {
		return f, errors.New("the eyes are not on a tile with enough room around them")
	}
	return f, f.Check()
}

func tile(line string) (kind string, t domain.AvatarTile, err error) {
	w := strings.Fields(line)
	fault := fmt.Errorf("%q does not say: tile x y points tone", line)
	if len(w) < 5 || kinds[w[0]] == nil || !slices.Contains(directions, w[3]) {
		return "", t, fault
	}
	x, e1 := strconv.ParseFloat(w[1], 64)
	y, e2 := strconv.ParseFloat(w[2], 64)
	tone, e3 := strconv.ParseFloat(w[4], 64)
	if errors.Join(e1, e2, e3) != nil {
		return "", t, fault
	}
	kind = w[0]
	t.Tone = domain.Ptr(max(0, min(9, tone)))
	for _, more := range w[5:] {
		if more == "mirror" {
			t.Flip = kind == "slant"
		} else if size, err := strconv.ParseFloat(more, 64); err == nil && kind == "half" {
			t.Size = max(leastHalf, min(mostHalf, size))
		}
	}
	points := float64(45 * slices.Index(directions, w[3]))
	if kind == "square" {
		points = math.Mod(points, 90)
	}
	t.Angle = math.Mod(points-ahead(kind, t.Flip)+720, 360)
	if max(math.Abs(x), math.Abs(y)) > reach {
		return "", t, fmt.Errorf("%q is out of reach: at most %v from the middle", line, reach)
	}
	corner := turned(middles[kind], t)
	t.X, t.Y = fine(x-corner.x), fine(y-corner.y)
	return kind, t, nil
}

func written(f domain.AvatarFigure) (d design) {
	number := func(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100+0, 'f', -1, 64) }
	for _, name := range f.Order {
		t := f.Tiles[slices.Index(domain.AvatarTiles, name)]
		kind := name
		for k, names := range kinds {
			if slices.Contains(names, name) {
				kind = k
			}
		}
		at := turned(middles[kind], t)
		points := t.Angle + ahead(kind, t.Flip)
		if t.Flip && kind != "slant" {
			points = t.Angle - ahead(kind, false)
		}
		tone := float64(9*slices.Index(fromDark, name)) / float64(len(fromDark)-1)
		if t.Tone != nil {
			tone = *t.Tone
		}
		line := []string{kind, number(at.x), number(at.y), directions[int(math.Round(math.Mod(points+1080, 360)/45))%8], number(tone)}
		if kind == "half" && t.Size > 0 && t.Size != 1 {
			line = append(line, number(t.Size))
		}
		if t.Flip && kind == "slant" {
			line = append(line, "mirror")
		}
		d.Tiles = append(d.Tiles, strings.Join(line, " "))
	}
	for _, e := range f.Eyes {
		d.Eyes = append(d.Eyes, [2]float64{e.X, e.Y})
	}
	d.EyeSize = f.EyeSize
	return d
}

var fromDark = []string{"d", "b", "slant", "a", "square", "c", "e"}
