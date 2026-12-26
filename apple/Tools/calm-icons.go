// Makes the app icons small without a change anyone can see.
//
//	go run apple/Tools/calm-icons.go <icon.png>…
//
// SwiftUI hides the steps of a gradient with random noise of one or two
// levels (of 255). Random noise cannot be compressed: an icon of 1024 pixels
// has about 1 MB of it, and iOS keeps every icon twice. This finds the smooth
// color behind the noise and hides the steps with a regular pattern instead.
// No pixel moves by more than maxMove levels; edges stay as they are.
//
// Run it on new icons from the appIcons snapshot test before you commit them.
package main

import (
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"sync"
	"sync/atomic"
)

const (
	reach   = 7   // pixels to each side that count for the smooth color
	unit    = 256 // the smooth color is kept in parts of a level
	maxMove = 2
)

// A 2×2 pattern for ordered dithering, in sixteenths: a small one repeats more
// often, so it compresses better than the usual 4×4.
var pattern = [2][2]int{{2, 10}, {14, 6}}

func main() {
	var wg sync.WaitGroup
	var failed atomic.Bool
	for _, path := range os.Args[1:] {
		wg.Go(func() {
			if err := calm(path); err != nil {
				fmt.Fprintln(os.Stderr, path+":", err)
				failed.Store(true)
			}
		})
	}
	wg.Wait()
	if failed.Load() {
		os.Exit(1)
	}
}

func calm(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	src, err := png.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	b := src.Bounds()
	in, out := image.NewRGBA(b), image.NewRGBA(b)
	draw.Draw(in, b, src, b.Min, draw.Src)
	if !in.Opaque() {
		return fmt.Errorf("has transparent pixels; only full square icons are possible")
	}
	w, h := b.Dx(), b.Dy()
	color := make([]int32, w*h*3)
	for i := range w * h {
		for c := range 3 {
			color[i*3+c] = int32(in.Pix[i*4+c]) * unit
		}
	}
	// A neighbor that differs by more than this belongs to another shape. The
	// second round has less noise in front of it.
	for _, noise := range []int32{3 * unit, unit} {
		color = smooth(color, w, h, noise)
	}
	for y := range h {
		for x := range w {
			at := y*w + x
			out.Pix[at*4+3] = 255
			for c := range 3 {
				me := int(in.Pix[at*4+c])
				steps := (int(color[at*3+c])*16 + unit/2) / unit // sixteenths of a level
				out.Pix[at*4+c] = uint8(min(me+maxMove, max(me-maxMove, (steps+pattern[y%2][x%2])/16)))
			}
		}
	}
	most, total := 0, 0
	for i, v := range out.Pix {
		d := int(v) - int(in.Pix[i])
		d = max(d, -d)
		most, total = max(most, d), total+d
	}
	before, err := os.Stat(path)
	if err != nil {
		return err
	}
	t, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(t, out); err != nil {
		return err
	}
	if err := t.Close(); err != nil {
		return err
	}
	after, err := os.Stat(path)
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d KB → %d KB, largest change %d of 255, average %.2f\n", path, before.Size()/1024, after.Size()/1024, most, float64(total)/float64(w*h*3))
	return nil
}

// smooth gives every pixel the average of the neighbors that are about the same.
func smooth(in []int32, w, h int, noise int32) []int32 {
	out := make([]int32, len(in))
	var wg sync.WaitGroup
	for y := range h {
		wg.Go(func() {
			for x := range w {
				for c := range 3 {
					me := in[(y*w+x)*3+c]
					var sum, n int32
					for yy := max(0, y-reach); yy <= min(h-1, y+reach); yy++ {
						for xx := max(0, x-reach); xx <= min(w-1, x+reach); xx++ {
							if v := in[(yy*w+xx)*3+c]; v-me <= noise && me-v <= noise {
								sum += v
								n++
							}
						}
					}
					out[(y*w+x)*3+c] = (sum + n/2) / n
				}
			}
		})
	}
	wg.Wait()
	return out
}
