// Package figures lets a brain draw shapes for avatars: seven tiles that form
// a dragon or a mushroom. The apps draw them (AcornTangram); this package asks
// for them and leaves out what would not look right.
package figures

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"acorn/internal/domain"
)

type point struct{ x, y float64 }

// corners of each tile in its own coordinates, as in AcornTangram.Tile.
var corners = func() map[string][]point {
	r := math.Sqrt2
	triangle := func(leg float64) []point { return []point{{0, 0}, {leg, 0}, {0, leg}} }
	return map[string][]point{"a": triangle(2), "b": triangle(2), "c": triangle(r), "d": triangle(1), "e": triangle(1),
		"square": {{0, 0}, {1, 0}, {1, 1}, {0, 1}}, "slant": {{0, 0}, {r, 0}, {r * 1.5, r / 2}, {r / 2, r / 2}}}
}()

// placed are the corners of the tiles in the coordinates of the figure.
func placed(f domain.AvatarFigure) map[string][]point {
	out := map[string][]point{}
	for i, name := range domain.AvatarTiles {
		t := f.Tiles[i]
		s, c := math.Sincos(t.Angle * math.Pi / 180)
		for _, q := range corners[name] {
			if t.Flip {
				q.y = -q.y
			}
			out[name] = append(out[name], point{t.X + q.x*c - q.y*s, t.Y + q.x*s + q.y*c})
		}
	}
	return out
}

// inside: p is in the polygon.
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

// nearest is the point of the edges that is nearest to p.
func nearest(poly []point, p point) (out point) {
	best := math.Inf(1)
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		dx, dy := b.x-a.x, b.y-a.y
		t := max(0, min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/(dx*dx+dy*dy)))
		q := point{a.x + t*dx, a.y + t*dy}
		if d := math.Hypot(p.x-q.x, p.y-q.y); d < best {
			best, out = d, q
		}
	}
	return out
}

// toEdge is the distance of p to the nearest edge.
func toEdge(poly []point, p point) float64 {
	q := nearest(poly, p)
	return math.Hypot(p.x-q.x, p.y-q.y)
}

func side(a, b, c point) float64 { return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x) }

// gap between two tiles; 0 when they touch.
func gap(p, q []point) float64 {
	best := math.Inf(1)
	for _, pair := range [][2][]point{{p, q}, {q, p}} {
		for _, v := range pair[0] {
			if inside(pair[1], v) {
				return 0
			}
			best = min(best, toEdge(pair[1], v))
		}
	}
	for i, a := range p {
		for j, c := range q {
			b, d := p[(i+1)%len(p)], q[(j+1)%len(q)]
			if side(a, b, c)*side(a, b, d) < 0 && side(c, d, a)*side(c, d, b) < 0 {
				return 0
			}
		}
	}
	return best
}

const (
	loose     = 0.4   // a gap that still reads as one figure; our own shapes have some
	widest    = 6.2   // a wider figure has small tiles; the brain is asked for 5.2
	eyeRadius = 0.092 // of half the frame, as TangramDrawing draws it
	eyeRoom   = 0.95  // so much of its radius must be free around the middle of an eye
	thick     = 0.13  // a tile has a lower side, and it covers what is right below
)

func size(at map[string][]point) (w, h float64) {
	low, high := point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	for _, poly := range at {
		for _, v := range poly {
			low, high = point{min(low.x, v.x), min(low.y, v.y)}, point{max(high.x, v.x), max(high.y, v.y)}
		}
	}
	return high.x - low.x, high.y - low.y
}

// frame is half the side of the picture, as AcornTangram.Figure has it.
func frame(at map[string][]point) float64 {
	w, h := size(at)
	return max(2.1, w/2+0.27, h/2+0.33)
}

// room is how far a point of a tile is from its edges and from the tiles in
// front; negative when it is not to be seen.
func room(f domain.AvatarFigure, at map[string][]point, tile string, p point) float64 {
	if !inside(at[tile], p) {
		return -1
	}
	best := toEdge(at[tile], p)
	for _, u := range f.Order[slices.Index(f.Order, tile)+1:] {
		best = min(best, distance(at[u], p))
	}
	return best
}

// distance is how far a point is from a tile in front of it, the lower side of that
// tile included; negative when the point is covered.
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

// mend repairs the slips that brains make most: a tile that floats a little way
// off, an eye that is cut or names the wrong tile, two eyes in one place. What
// is further off stays, and is a fault.
func mend(f *domain.AvatarFigure) {
	pullTiles(f)
	at := placed(*f)
	for i, e := range f.Eyes {
		if inside(at[e.Tile], point{e.X, e.Y}) {
			continue
		}
		for _, u := range f.Order { // the last one is in front
			if inside(at[u], point{e.X, e.Y}) {
				f.Eyes[i].Tile = u
			}
		}
	}
	moveEyes(f, at)
	if touching(*f, at) {
		f.Eyes = f.Eyes[:1]
	}
}

// pullTiles moves tiles that float to the nearest part of the figure.
func pullTiles(f *domain.AvatarFigure) {
	const far = 1.2
	at := placed(*f)
	held, free := []string{"a"}, slices.Clone(domain.AvatarTiles[1:])
	for len(free) > 0 {
		next, way := "", point{math.Inf(1), 0}
		for _, t := range free {
			for _, h := range held {
				if w := toward(at[t], at[h]); math.Hypot(w.x, w.y) < math.Hypot(way.x, way.y) {
					next, way = t, w
				}
			}
		}
		if d := math.Hypot(way.x, way.y); d > far {
			return
		} else if d >= loose {
			i := slices.Index(domain.AvatarTiles, next)
			f.Tiles[i].X, f.Tiles[i].Y = fine(f.Tiles[i].X+way.x), fine(f.Tiles[i].Y+way.y)
			for j := range f.Eyes {
				if e := &f.Eyes[j]; e.Tile == next {
					e.X, e.Y = fine(e.X+way.x), fine(e.Y+way.y)
				}
			}
			at = placed(*f)
		}
		held = append(held, next)
		free = slices.DeleteFunc(free, func(t string) bool { return t == next })
	}
}

// toward is the shortest move that brings p to q; none when they touch.
func toward(p, q []point) point {
	d := gap(p, q)
	if d == 0 {
		return point{}
	}
	for _, v := range p {
		if n := nearest(q, v); math.Hypot(n.x-v.x, n.y-v.y) <= d+1e-9 {
			return point{n.x - v.x, n.y - v.y}
		}
	}
	for _, v := range q {
		if n := nearest(p, v); math.Hypot(n.x-v.x, n.y-v.y) <= d+1e-9 {
			return point{v.x - n.x, v.y - n.y}
		}
	}
	return point{}
}

// moveEyes moves an eye that is cut to the nearest place of its tile where it
// is whole.
func moveEyes(f *domain.AvatarFigure, at map[string][]point) {
	const far, step = 0.6, 0.02
	need := eyeRadius*f.EyeSize*frame(at)*eyeRoom + 0.001
	for i, e := range f.Eyes {
		if room(*f, at, e.Tile, point{e.X, e.Y}) >= need {
			continue
		}
		best := far
		for dx := -far; dx <= far; dx += step {
			for dy := -far; dy <= far; dy += step {
				if d := math.Hypot(dx, dy); d < best && room(*f, at, e.Tile, point{e.X + dx, e.Y + dy}) >= need {
					best = d
					f.Eyes[i].X, f.Eyes[i].Y = fine(e.X+dx), fine(e.Y+dy)
				}
			}
		}
	}
}

// touching: the two eyes run into each other.
func touching(f domain.AvatarFigure, at map[string][]point) bool {
	return len(f.Eyes) == 2 && math.Hypot(f.Eyes[0].X-f.Eyes[1].X, f.Eyes[0].Y-f.Eyes[1].Y) < eyeRadius*f.EyeSize*frame(at)*2.2
}

// Faults are what a stranger would see at once: a tile that floats alone, an
// eye that is cut. The words go back to the brain. The figure passed Check.
func Faults(f domain.AvatarFigure) []string {
	var out []string
	at := placed(f)

	near, todo := map[string]bool{"a": true}, []string{"a"}
	for len(todo) > 0 {
		t := todo[0]
		todo = todo[1:]
		for _, u := range domain.AvatarTiles {
			if !near[u] && gap(at[t], at[u]) < loose {
				near[u] = true
				todo = append(todo, u)
			}
		}
	}
	if len(near) < len(domain.AvatarTiles) {
		alone := slices.DeleteFunc(slices.Clone(domain.AvatarTiles), func(t string) bool { return near[t] })
		out = append(out, "these tiles float apart from tile a: "+strings.Join(alone, ", "))
	}

	w, h := size(at)
	if max(w, h) > widest {
		out = append(out, fmt.Sprintf("it is too large: %.1f wide and %.1f high, at most 5.2", w, h))
	}

	r := eyeRadius * f.EyeSize * frame(at)
	for i, e := range f.Eyes {
		p := point{e.X, e.Y}
		if !inside(at[e.Tile], p) {
			out = append(out, fmt.Sprintf("eye %d is not on tile %s", i+1, e.Tile))
			continue
		}
		if toEdge(at[e.Tile], p) < r*eyeRoom {
			out = append(out, fmt.Sprintf("eye %d is cut by the edge of tile %s", i+1, e.Tile))
		}
		for _, u := range f.Order[slices.Index(f.Order, e.Tile)+1:] {
			if distance(at[u], p) < r*eyeRoom {
				out = append(out, fmt.Sprintf("eye %d is covered by tile %s", i+1, u))
			}
		}
	}
	if touching(f, at) {
		out = append(out, "the eyes touch each other")
	}
	return out
}
