package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

/*
Margin drawn around each screenshot, per side, in pixels.

Enough for a border and a shadow to have somewhere to fall, which is what keeps
a card from looking torn out, and no more: the image grows by 16px per axis.
*/
const padding = 8

/*
The app's own page background, per theme -- ui/src/index.css. Light is
Gravity's default (--g-color-private-white-1000-solid, effectively #fff, never
overridden); dark is the app's own override of --g-color-base-background to
--telescope-surface-900.

Hardcoded rather than sampled from the image, which is what this code tried
three times and broke three times: a rounded card's anti-aliased corner, the
log row drawer's real 4px severity-coloured top border, and the graph card's
own "outlined" Card border (ui/src/explorer/Explorer.tsx) each fooled a
different sampling heuristic into painting a chunk of margin in a colour that
belonged to the element, not the page. Every shot this task takes sits on one
of exactly these two colours, and that almost never changes -- see the
comment at index.css's dark override.
*/
var pageBackground = map[string]color.Color{
	"light": color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
	"dark":  color.RGBA{R: 0x24, G: 0x2b, B: 0x2b, A: 0xff},
}

/*
pad redraws every PNG in dir with a margin around it.

Done here rather than by widening Playwright's clip, which was the obvious way
and the wrong one: the explorer stacks its parts with an 8px gap, so a wider
clip photographs the neighbours -- half a query editor above the histogram, a
truncated notice below it.
*/
func pad(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".png") {
			continue
		}
		if err := padFile(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func padFile(path string) error {
	bg, err := backgroundFor(path)
	if err != nil {
		return err
	}

	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	src, err := png.Decode(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}

	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()+padding*2, b.Dy()+padding*2))
	draw.Draw(out, out.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(padding, padding, padding+b.Dx(), padding+b.Dy()), src, b.Min, draw.Src)

	// Written whole and moved into place, so an interrupted run cannot leave a
	// half-written PNG where a good one was.
	tmp := path + ".tmp"
	w, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("create %s: %w", tmp, err)
	}
	if err := png.Encode(w, out); err != nil {
		w.Close()
		os.Remove(tmp)
		return fmt.Errorf("encode %s: %w", tmp, err)
	}
	if err := w.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// backgroundFor picks the page colour by the file's own _light/_dark suffix
// -- the same convention shots.spec.ts names every shot with.
func backgroundFor(path string) (color.Color, error) {
	name := strings.TrimSuffix(filepath.Base(path), ".png")
	for theme, c := range pageBackground {
		if strings.HasSuffix(name, "_"+theme) {
			return c, nil
		}
	}
	return nil, fmt.Errorf("%s: name doesn't end in _light or _dark, can't tell which page background to pad with", path)
}
