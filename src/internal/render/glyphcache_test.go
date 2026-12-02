package render

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/kgfly/SimpleNvimEditor/internal/config"
	"github.com/kgfly/SimpleNvimEditor/internal/uistate"
)

// newContext returns a layout.Context rendering at the given pixel density.
func newContext(ops *op.Ops, px image.Point, scale float32) layout.Context {
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(px),
	}
}

// testFonts builds a real shaper and measures cells at the given scale.
func testFonts(t testing.TB, scale float32, px image.Point) Fonts {
	t.Helper()
	cfg := config.Default()
	f := Fonts{
		Shaper: NewShaper(),
		Face:   FontFace(cfg.Editor),
		Size:   unit.Sp(cfg.Editor.FontSize),
	}
	var ops op.Ops
	f.Metrics = Measure(newContext(&ops, px, scale), f.Shaper, f.Face, f.Size)
	return f
}

// gridSnapshot builds a snapshot whose cells cycle through a few characters
// and highlights, approximating real screen content.
func gridSnapshot(cols, rows int) uistate.Snapshot {
	const alphabet = "abcdefgh 1234"
	data := make([][]uistate.Cell, rows)
	for r := range data {
		data[r] = make([]uistate.Cell, cols)
		for c := range data[r] {
			data[r][c] = uistate.Cell{
				Text: string(alphabet[(r+c)%len(alphabet)]),
				HlID: (r + c) % 3,
			}
		}
	}
	return uistate.Snapshot{
		Grids:  map[int]uistate.GridView{1: {ID: 1, Rows: rows, Cols: cols, Data: data}},
		Cursor: uistate.Cursor{GridID: 1},
	}
}

// TestGlyphCacheReusesRepeatedCells is the unit-level regression test for
// the editor stalling while a window is resized.
//
// Terminal grids are highly repetitive, so shaping every cell independently
// repeats the same expensive work tens of thousands of times per frame. The
// cache must collapse that to one entry per distinct string, and the entry
// count must not grow with the number of cells drawn.
func TestGlyphCacheReusesRepeatedCells(t *testing.T) {
	px := image.Pt(800, 600)
	fonts := testFonts(t, 1, px)

	var ops op.Ops
	gtx := newContext(&ops, px, 1)
	cache := newGlyphCache(gtx, fonts)

	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	for i := 0; i < 5000; i++ {
		drawText(gtx, cache, i, 0, "a", white)
	}
	if n := len(cache.shaped); n != 1 {
		t.Fatalf("5000 identical cells produced %d cache entries, want 1", n)
	}

	// Color is applied when painting, so the shaping is shared.
	drawText(gtx, cache, 0, 0, "a", color.NRGBA{R: 255, A: 255})
	if n := len(cache.shaped); n != 1 {
		t.Errorf("same glyph in a new color gave %d entries, want 1", n)
	}

	cache.shape("b")
	if n := len(cache.shaped); n != 2 {
		t.Errorf("new glyph gave %d entries, want 2", n)
	}
}

// TestGridRunIsOnePath guards the fix for terminal windows freezing while
// output streamed: painting each cell as its own path made every frame pack
// and stencil tens of thousands of paths. A same-highlight run that stays on
// screen must reach the GPU as a single path, however many cells it spans,
// while content that is new this frame is drawn per cell, since building a
// run path that is used only once costs more than it saves.
func TestGridRunIsOnePath(t *testing.T) {
	px := image.Pt(800, 600)
	fonts := testFonts(t, 1, px)

	row := func(shift int) uistate.Snapshot {
		cells := make([]uistate.Cell, 80)
		for i := range cells {
			cells[i] = uistate.Cell{Text: string(rune('a' + (i+shift)%26))}
		}
		return uistate.Snapshot{
			Grids:  map[int]uistate.GridView{1: {ID: 1, Rows: 1, Cols: len(cells), Data: [][]uistate.Cell{cells}}},
			Cursor: uistate.Cursor{GridID: 1},
		}
	}
	frame := func(snap uistate.Snapshot) int {
		var ops op.Ops
		gtx := newContext(&ops, px, 1)
		cache := newGlyphCache(gtx, fonts)
		defer cache.finish()
		drawGrid(gtx, fonts, cache, snap.Highlight, snap.Grids[1], image.Point{}, HoverLink{})
		return cache.paths
	}

	for i, step := range []struct {
		snap  uistate.Snapshot
		paths int
		what  string
	}{
		{row(0), 80, "a new run"},
		{row(0), 1, "a run kept on screen"},
		{row(0), 1, "a run kept on screen"},
		{row(1), 80, "a changed run"},
		{row(1), 1, "a run kept on screen"},
	} {
		if n := frame(step.snap); n != step.paths {
			t.Errorf("frame %d: %s was painted as %d paths, want %d", i, step.what, n, step.paths)
		}
	}
}

// rasterize renders through Gio's headless GPU backend and returns the
// resulting pixels, so tests can compare what the user actually sees rather
// than a proxy for it. It skips when no GPU context is available.
func rasterize(t *testing.T, px image.Point, draw func(gtx layout.Context)) *image.RGBA {
	t.Helper()
	w, err := headless.NewWindow(px.X, px.Y)
	if err != nil {
		t.Skipf("headless GPU unavailable: %v", err)
	}
	defer w.Release()

	var ops op.Ops
	draw(newContext(&ops, px, 1))

	if err := w.Frame(&ops); err != nil {
		t.Fatalf("headless frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: px})
	if err := w.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	return img
}

// labelWidget draws txt as a standalone widget.Label at the top-left of
// gtx's current transform: the per-cell reference the batched renderer must
// reproduce.
func labelWidget(gtx layout.Context, fonts Fonts, txt string, material op.CallOp) {
	widget.Label{MaxLines: 1}.Layout(unconstrained(gtx), fonts.Shaper, fonts.Face, fonts.Size, txt, material)
}

// drawUncached reproduces the pre-cache drawing path, shaping every cell on
// its own. It exists solely as the reference the cached renderer is
// compared against, so an optimization that quietly changed the output
// cannot pass unnoticed.
func drawUncached(gtx layout.Context, fonts Fonts, snap uistate.Snapshot) {
	_, defBg := snap.Highlight.DefaultColors()
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, defBg, clip.Rect(image.Rect(0, 0, size.X, size.Y)).Op())

	gv := snap.Grids[1]
	cw, ch := fonts.Metrics.CellWidth, fonts.Metrics.CellHeight
	for row, cells := range gv.Data {
		y := row * ch
		col := 0
		for col < len(cells) {
			runStart := col
			hlID := cells[col].HlID
			for col < len(cells) && cells[col].HlID == hlID {
				col++
			}
			x := runStart * cw
			fg, bg := snap.Highlight.Resolve(hlID)
			paint.FillShape(gtx.Ops, bg, clip.Rect(image.Rect(x, y, x+(col-runStart)*cw, y+ch)).Op())
			for i, cell := range cells[runStart:col] {
				if cell.Text == "" || cell.Text == " " {
					continue
				}
				off := op.Offset(image.Pt(x+i*cw, y)).Push(gtx.Ops)
				m := op.Record(gtx.Ops)
				paint.ColorOp{Color: fg}.Add(gtx.Ops)
				labelWidget(gtx, fonts, cell.Text, m.Stop())
				off.Pop()
			}
		}
	}
	drawCursor(gtx, fonts, newGlyphCache(gtx, fonts), snap)
}

// TestCachedRenderMatchesUncached is the correctness proof for the glyph
// cache: whether a run's glyphs share one path (runs kept on screen) or are
// painted per cell (new content), it must draw what a label per cell draws,
// with each glyph at the same position.
//
// Unlike a label, the cache does not clip each cell to its line box, and
// glyphs sharing a path are rasterized together; either can nudge an
// anti-aliased edge pixel by a few levels. Anything larger (a glyph moved,
// clipped, dropped or recolored) changes pixels by far more than maxDelta.
func TestCachedRenderMatchesUncached(t *testing.T) {
	px := image.Pt(400, 300)
	fonts := testFonts(t, 1, px)

	for _, tc := range []struct {
		name     string
		snap     uistate.Snapshot
		kept     bool // drawn in the previous frame too, so runs are batched
		maxDelta int
	}{
		{"cell-runs", gridSnapshot(40, 15), true, 0},
		{"long-runs-new", runSnapshot(40, 15), false, 8},
		{"long-runs-kept", runSnapshot(40, 15), true, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cached := rasterize(t, px, func(gtx layout.Context) {
				if tc.kept {
					var ops op.Ops
					Frame(newContext(&ops, px, 1), fonts, tc.snap)
				} else {
					acquireRunPaths(nil) // forget runs kept by earlier cases
				}
				Frame(gtx, fonts, tc.snap)
			})
			uncached := rasterize(t, px, func(gtx layout.Context) {
				drawUncached(gtx, fonts, tc.snap)
			})

			if d := maxChannelDelta(cached, uncached); d > tc.maxDelta {
				t.Errorf("cached rendering differs from per-cell shaping by up to %d levels (allowed %d); the cache changed what the user sees", d, tc.maxDelta)
			}
		})
	}
}

func maxChannelDelta(a, b *image.RGBA) int {
	worst := 0
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		worst = max(worst, d, -d)
	}
	return worst
}

// runSnapshot is like gridSnapshot but with one highlight per row, so whole
// rows are batched into shared paths, and it mixes in wide CJK and color
// emoji (which come from fallback faces and bitmaps) to cover those too.
// Like a real Nvim session it has opaque default colors.
func runSnapshot(cols, rows int) uistate.Snapshot {
	snap := gridSnapshot(cols, rows)
	state := uistate.New()
	state.Apply([][]interface{}{
		{"default_colors_set", []interface{}{int64(0xd0d0d0), int64(0x101820), int64(0), int64(0), int64(0)}},
		{"hl_attr_define", []interface{}{int64(1), map[string]interface{}{"foreground": int64(0xff8800)}, map[string]interface{}{}, []interface{}{}}},
		{"hl_attr_define", []interface{}{int64(2), map[string]interface{}{"foreground": int64(0x00aaff), "background": int64(0x303030)}, map[string]interface{}{}, []interface{}{}}},
	})
	snap.Highlight = state.Snapshot().Highlight
	data := snap.Grids[1].Data
	for r := range data {
		for c := range data[r] {
			data[r][c].HlID = r % 3
		}
		if cols >= 8 {
			data[r][2], data[r][3] = uistate.Cell{Text: "\u4e2d", HlID: r % 3}, uistate.Cell{HlID: r % 3}
			data[r][5], data[r][6] = uistate.Cell{Text: "\U0001F436", HlID: r % 3}, uistate.Cell{HlID: r % 3}
		}
	}
	return snap
}

// TestFrameIsDeterministic guards against the cache introducing frame-to-
// frame variation: the same snapshot must always rasterize identically.
func TestFrameIsDeterministic(t *testing.T) {
	px := image.Pt(400, 300)
	fonts := testFonts(t, 1, px)
	snap := gridSnapshot(40, 15)

	draw := func(gtx layout.Context) { Frame(gtx, fonts, snap) }
	first := rasterize(t, px, draw)
	if got := rasterize(t, px, draw); !bytes.Equal(got.Pix, first.Pix) {
		t.Error("the same snapshot rasterized differently on a second frame")
	}
}

func TestFrameUnderlinesHoveredLinkRange(t *testing.T) {
	px := image.Pt(200, 60)
	fonts := testFonts(t, 1, px)
	state := uistate.New()
	state.Apply([][]interface{}{
		{"grid_resize", []interface{}{1, 10, 2}},
	})
	snap := state.Snapshot()
	hover := HoverLink{Active: true, GridID: 1, Row: 0, StartCol: 2, EndCol: 5}

	plain := rasterize(t, px, func(gtx layout.Context) {
		Frame(gtx, fonts, snap)
	})
	underlined := rasterize(t, px, func(gtx layout.Context) {
		Frame(gtx, fonts, snap, hover)
	})
	y := min(fonts.Metrics.CellHeight-fonts.Metrics.Baseline+1, fonts.Metrics.CellHeight-1)
	for col := hover.StartCol; col < hover.EndCol; col++ {
		x := col*fonts.Metrics.CellWidth + fonts.Metrics.CellWidth/2
		if underlined.RGBAAt(x, y) == plain.RGBAAt(x, y) {
			t.Errorf("hover did not change underline pixel in column %d", col)
		}
	}
	x := fonts.Metrics.CellWidth / 2
	if underlined.RGBAAt(x, y) != plain.RGBAAt(x, y) {
		t.Error("hover changed a pixel outside the link range")
	}

	overlineY := min(fonts.Metrics.Baseline+1, fonts.Metrics.CellHeight-1)
	x = hover.StartCol*fonts.Metrics.CellWidth + fonts.Metrics.CellWidth/2
	if overlineY != y && underlined.RGBAAt(x, overlineY) != plain.RGBAAt(x, overlineY) {
		t.Error("hover drew a line above the text")
	}
}

// TestFrameRendersAtEitherDisplayDensity is the cross-monitor regression
// test. A low-DPI panel has smaller cells and therefore *more* of them for
// the same physical screen, which is exactly the case where the per-cell
// cost hurt most: the 3440x1378 external monitor yields a 491x91 grid
// (~45k cells) versus ~23k on the Retina built-in.
func TestFrameRendersAtEitherDisplayDensity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scale float32
		px    image.Point
	}{
		{"retina-2x", 2, image.Pt(2400, 1536)},
		{"external-1x", 1, image.Pt(3440, 1378)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fonts := testFonts(t, tc.scale, tc.px)
			if fonts.Metrics.CellWidth < 1 || fonts.Metrics.CellHeight < 1 {
				t.Fatalf("bad metrics at scale %v: %+v", tc.scale, fonts.Metrics)
			}
			cols := tc.px.X / fonts.Metrics.CellWidth
			rows := tc.px.Y / fonts.Metrics.CellHeight

			var ops op.Ops
			gtx := newContext(&ops, tc.px, tc.scale)
			Frame(gtx, fonts, gridSnapshot(cols, rows))
		})
	}
}
