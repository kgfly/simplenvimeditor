// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"testing"

	"gioui.org/internal/f32"
)

func BenchmarkPacker(b *testing.B) {
	var p packer
	p.maxDims = image.Point{X: 4096, Y: 4096}
	for i := 0; b.Loop(); i++ {
		p.clear()
		p.newPage()
		for k := range 500 {
			_, ok := p.tryAdd(xy(k))
			if !ok {
				b.Fatal("add failed", i, k, xy(k))
			}
		}
	}
}

func xy(v int) image.Point {
	return image.Point{
		X: ((v / 16) % 16) + 8,
		Y: (v % 16) + 8,
	}
}

// TestPackStencilsSharesIdenticalStencils checks that paths whose stencils
// are identical (the same path at the same sub-pixel position within the
// same size of clip, as with repeated text glyphs) share one atlas
// placement, while any difference gets a stencil of its own.
func TestPackStencilsSharesIdenticalStencils(t *testing.T) {
	var r renderer
	r.packer.maxDims = image.Point{X: 4096, Y: 4096}
	glyph := opKey{outline: true}
	glyph.sx, glyph.sy = 1, 1
	other := glyph
	other.sx = 2
	at := func(key opKey, x, y float32) *pathOp {
		p := &pathOp{pathKey: key, off: f32.Point{X: x, Y: y}, path: true}
		p.clip = image.Rect(int(x), int(y)-10, int(x)+8, int(y)+3)
		return p
	}
	ops := []*pathOp{
		at(glyph, 10.25, 20),
		at(glyph, 50.25, 80),   // same stencil, elsewhere
		at(glyph, 90.5, 20),    // other sub-pixel position
		at(other, 10.25, 20),   // other path
		at(glyph, 130.25, 140), // same stencil again
	}
	r.packStencils(&ops)

	want := []bool{false, true, false, false, true}
	for i, p := range ops {
		if p.shared != want[i] {
			t.Errorf("path %d: shared = %v, want %v", i, p.shared, want[i])
		}
	}
	if ops[1].place != ops[0].place || ops[4].place != ops[0].place {
		t.Error("identical stencils were given different placements")
	}
	if ops[2].place == ops[0].place || ops[3].place == ops[0].place {
		t.Error("distinct stencils share a placement")
	}
}
