package figures

import (
	"math"
	"slices"

	"acorn/internal/domain"
)

type point struct{ x, y float64 }

const halfSteps = 24

var corners = func() map[string][]point {
	r := math.Sqrt2
	triangle := func(leg float64) []point { return []point{{0, 0}, {leg, 0}, {0, leg}} }
	var half []point
	for i := range halfSteps + 1 {
		s, c := math.Sincos(float64(i) * math.Pi / halfSteps)
		half = append(half, point{c, s})
	}
	return map[string][]point{"a": triangle(2), "b": triangle(2), "c": triangle(r), "d": triangle(1), "e": triangle(1),
		"square": {{0, 0}, {1, 0}, {1, 1}, {0, 1}}, "slant": {{0, 0}, {r, 0}, {r * 1.5, r / 2}, {r / 2, r / 2}}, "f": half, "g": half}
}()

func turned(q point, t domain.AvatarTile) point {
	s, c := math.Sincos(t.Angle * math.Pi / 180)
	if t.Flip {
		q.y = -q.y
	}
	if t.Size > 0 {
		q.x, q.y = q.x*t.Size, q.y*t.Size
	}
	return point{t.X + q.x*c - q.y*s, t.Y + q.x*s + q.y*c}
}

func placed(f domain.AvatarFigure) map[string][]point {
	out := map[string][]point{}
	for i, t := range f.Tiles {
		name := domain.AvatarTiles[i]
		if !slices.Contains(f.Order, name) {
			continue
		}
		for _, q := range corners[name] {
			out[name] = append(out[name], turned(q, t))
		}
	}
	return out
}

func inside(poly []point, p point) bool {
	in := false
	for i, a := range poly {
		b := poly[(i+len(poly)-1)%len(poly)]
		if (a.y > p.y) != (b.y > p.y) && p.x < (b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

func toEdge(poly []point, p point) float64 {
	best := math.Inf(1)
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		dx, dy := b.x-a.x, b.y-a.y
		t := max(0, min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/(dx*dx+dy*dy)))
		best = min(best, math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy))
	}
	return best
}

const (
	eyeRadius = 0.092
	eyeRoom   = 1.08
	eyeApart  = 2.4

	frameLeast = 2.1
	frameSides = 0.27
	frameEnds  = 0.33

	thick = 0.13
)

func frame(at map[string][]point) float64 {
	low, high := point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	for _, poly := range at {
		for _, v := range poly {
			low, high = point{min(low.x, v.x), min(low.y, v.y)}, point{max(high.x, v.x), max(high.y, v.y)}
		}
	}
	return max(frameLeast, (high.x-low.x)/2+frameSides, (high.y-low.y)/2+frameEnds)
}

func distance(front []point, p point) float64 {
	best := math.Inf(1)
	for _, up := range []float64{0, thick / 3, thick * 2 / 3, thick} {
		q := point{p.x, p.y + up}
		if inside(front, q) {
			return -1
		}
		best = min(best, toEdge(front, q))
	}
	return best
}

type face struct {
	order []string
	at    map[string][]point
	big   float64
}

func (f face) top(p point) string {
	for _, tile := range slices.Backward(f.order) {
		if inside(f.at[tile], p) {
			return tile
		}
	}
	return ""
}

func (f face) free(p point, size float64) bool {
	tile, need := f.top(p), eyeRadius*eyeRoom*f.big*size
	if tile == "" || toEdge(f.at[tile], p) < need {
		return false
	}
	for _, front := range f.order[slices.Index(f.order, tile)+1:] {
		if distance(f.at[front], p) < need {
			return false
		}
	}
	return true
}

func settleEyes(f *domain.AvatarFigure) bool {
	const far, step = 0.84, 0.06
	fc := face{f.Order, placed(*f), 0}
	fc.big = frame(fc.at)
	left, right := point{f.Eyes[0].X, f.Eyes[0].Y}, point{f.Eyes[len(f.Eyes)-1].X, f.Eyes[len(f.Eyes)-1].Y}
	if left.x > right.x {
		left, right = right, left
	}
	single := len(f.Eyes) == 1
	mid, half := point{(left.x + right.x) / 2, (left.y + right.y) / 2}, (right.x-left.x)/2
	best, wanted := math.Inf(1), f.EyeSize
	try := func(p point, half, size, cost float64) {
		if cost >= best || !single && half < eyeRadius*eyeApart/2*fc.big*size {
			return
		}
		l, r := point{p.x - half, p.y}, point{p.x + half, p.y}
		if !fc.free(l, size) || !single && !fc.free(r, size) {
			return
		}
		best, f.EyeSize = cost, fine(size)
		f.Eyes = []domain.AvatarEye{{Tile: fc.top(l), X: fine(l.x), Y: fine(l.y)}}
		if !single {
			f.Eyes = append(f.Eyes, domain.AvatarEye{Tile: fc.top(r), X: fine(r.x), Y: fine(r.y)})
		}
	}
	aside := 1.0
	if math.Abs(mid.x) < 0.02 {
		aside = 1.6
	}
	for _, size := range []float64{wanted, wanted * 0.9, 0.8, 0.7, 0.6} {
		if size > wanted {
			continue
		}
		for dx := -far; dx <= far+step/2; dx += step {
			for dy := -far; dy <= far+step/2; dy += step {
				for wider := -0.25; wider <= 0.3; wider += 0.05 {
					w := math.Round(wider*100) / 100
					if single {
						w = 0
					}
					x, y := math.Round(dx*100)/100, math.Round(dy*100)/100
					try(point{mid.x + x, mid.y + y}, half+w, size, math.Hypot(x*aside, y)+0.8*math.Abs(w)+1.5*(wanted-size))
				}
			}
		}
	}
	return !math.IsInf(best, 1)
}

func fine(v float64) float64 { return math.Round(v*1000) / 1000 }
