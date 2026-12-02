package render

import (
	"image"
	"image/color"
	"sync"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"
)

// SolidMaterial records a reusable paint material for a solid color. It is
// a small convenience used outside the hot per-cell path (e.g. by callers
// that just want to draw one string, like future chrome widgets).
func SolidMaterial(ops *op.Ops, c color.NRGBA) op.CallOp {
	m := op.Record(ops)
	paint.ColorOp{Color: c}.Add(ops)
	return m.Stop()
}

// glyphCache memoizes shaped cell text within a single frame and decides
// how many paths carry the glyphs of each highlight run.
//
// A terminal grid is enormously repetitive: a full screen is tens of
// thousands of cells drawn from only a few dozen distinct strings, so each
// distinct string is shaped once per frame and reused.
//
// The number of paths matters even more than shaping. Drawing every cell as
// its own path makes the GPU renderer pack, stencil and issue draw calls for
// ~20-45k paths per frame (50-110 ms on a full screen), which pegged the UI
// thread whenever a terminal streamed output. Gluing a run's glyphs into
// one path cuts that to roughly one path per run, but a run path is only
// cheap once built: building one converts every glyph outline and uploads a
// new vertex buffer, which costs more than per-cell drawing when the content
// is new every frame. So runs are batched adaptively (see runPathCache):
// content seen in the previous frame (static text, scrolled lines) reuses
// its run path, while new content is drawn per cell from the shaper's
// per-glyph paths, exactly as before. Either way every glyph keeps its exact
// grid position, so none of the sub-pixel drift that per-cell placement
// exists to avoid can creep back in.
type glyphCache struct {
	fonts  Fonts
	params text.Parameters
	shaped map[string][]text.Glyph
	runs   *runPathCache

	// pending holds the glyphs added since the last flush, one batch per
	// baseline (Gio's Shape ignores Y, so differing baselines, e.g. a
	// fallback emoji face, must not share a path).
	pending []glyphBatch
	// bitmapCells are the queued cells that may hold bitmap glyphs (color
	// emoji). See flush.
	bitmapCells []bitmapCell
	cellSeq     int

	// paths counts the glyph paths painted this frame.
	paths int
}

type glyphBatch struct {
	baseline int32
	glyphs   []text.Glyph
	cells    []batchCell
	lastSeq  int
}

// batchCell is a cell's top-left and the index in its batch's glyphs where
// the cell's glyphs start.
type batchCell struct {
	x, y, start int
}

type bitmapCell struct {
	x, y int
	text string
}

func newGlyphCache(gtx layout.Context, fonts Fonts) *glyphCache {
	// Mirror the parameters widget.Label uses for an unconstrained,
	// single-line label so glyphs are shaped and placed identically.
	cs := unconstrained(gtx).Constraints
	return &glyphCache{
		fonts: fonts,
		params: text.Parameters{
			Font:     fonts.Face,
			PxPerEm:  fixed.I(gtx.Sp(fonts.Size)),
			MaxLines: 1,
			MaxWidth: cs.Max.X,
			MinWidth: cs.Min.X,
			Locale:   gtx.Locale,
		},
		shaped: make(map[string][]text.Glyph),
		runs:   acquireRunPaths(fonts.Shaper),
	}
}

// finish ends the frame, handing the run paths on to the next one.
func (c *glyphCache) finish() {
	releaseRunPaths(c.runs)
	c.runs = nil
}

// shape returns the glyphs of s laid out with their dot relative to the
// top-left of a cell, shaping s on first use and reusing it thereafter.
func (c *glyphCache) shape(s string) []text.Glyph {
	if gs, ok := c.shaped[s]; ok {
		return gs
	}
	c.fonts.Shaper.LayoutString(c.params, s)
	var gs []text.Glyph
	lines := 0
	for g, ok := c.fonts.Shaper.NextGlyph(); ok; g, ok = c.fonts.Shaper.NextGlyph() {
		gs = append(gs, g)
		// Same single-line cut-off widget.Label applies with MaxLines: 1.
		if g.Flags&text.FlagLineBreak != 0 {
			lines++
		}
		if lines == 1 && g.Flags&text.FlagParagraphBreak != 0 {
			break
		}
	}
	c.shaped[s] = gs
	return gs
}

// add queues s to be drawn with its cell's top-left at (x, y). Nothing is
// painted until flush.
func (c *glyphCache) add(x, y int, s string) {
	if !isASCII(s) {
		c.bitmapCells = append(c.bitmapCells, bitmapCell{x: x, y: y, text: s})
	}
	c.cellSeq++
	for _, g := range c.shape(s) {
		baseline := int32(y) + g.Y
		g.X += fixed.I(x)
		b := c.batch(baseline)
		if b.lastSeq != c.cellSeq {
			b.lastSeq = c.cellSeq
			b.cells = append(b.cells, batchCell{x: x, y: y, start: len(b.glyphs)})
		}
		b.glyphs = append(b.glyphs, g)
	}
}

func (c *glyphCache) batch(baseline int32) *glyphBatch {
	for i := range c.pending {
		if c.pending[i].baseline == baseline {
			return &c.pending[i]
		}
	}
	// Reuse a slot left by an earlier flush, keeping its buffers.
	n := len(c.pending)
	if n < cap(c.pending) {
		c.pending = c.pending[:n+1]
	} else {
		c.pending = append(c.pending, glyphBatch{})
	}
	b := &c.pending[n]
	b.baseline = baseline
	b.glyphs = b.glyphs[:0]
	b.cells = b.cells[:0]
	b.lastSeq = 0
	return b
}

// flush paints every queued glyph in fg and empties the queue. A batch is
// painted as one path when its run path is cached, and per cell otherwise.
//
// Bitmap glyphs (color emoji) are images rather than paths, so batching
// them saves nothing; they are drawn per cell, through the same transforms
// as a lone label, so their resampling is bit-for-bit unchanged. Only
// non-ASCII cells are visited: ASCII always comes from an outline face.
func (c *glyphCache) flush(gtx layout.Context, fg color.NRGBA) {
	for i := range c.pending {
		b := &c.pending[i]
		gs := b.glyphs
		switch {
		case len(gs) == 0:
		case len(b.cells) > 1 && c.runs.lookup(gs):
			c.paint(gtx, image.Point{}, f32.Pt(float32(gs[0].X)/64, float32(b.baseline)), c.runs.path(c.fonts.Shaper, gs), fg)
		default:
			// The same transforms a lone label uses, so drawing per cell
			// is bit-for-bit what it always was.
			for j, cell := range b.cells {
				end := len(gs)
				if j+1 < len(b.cells) {
					end = b.cells[j+1].start
				}
				cgs := gs[cell.start:end]
				dot := f32.Pt(float32(cgs[0].X-fixed.I(cell.x))/64, float32(b.baseline)-float32(cell.y))
				c.paint(gtx, image.Pt(cell.x, cell.y), dot, c.fonts.Shaper.Shape(cgs), fg)
			}
		}
		b.glyphs = b.glyphs[:0]
		b.cells = b.cells[:0]
	}
	c.pending = c.pending[:0]

	for _, cell := range c.bitmapCells {
		gs := c.shape(cell.text)
		if len(gs) == 0 {
			continue
		}
		off := op.Offset(image.Pt(cell.x, cell.y)).Push(gtx.Ops)
		t := op.Affine(f32.AffineId().Offset(f32.Pt(float32(gs[0].X)/64, float32(gs[0].Y)))).Push(gtx.Ops)
		c.fonts.Shaper.Bitmaps(gs).Add(gtx.Ops)
		t.Pop()
		off.Pop()
	}
	c.bitmapCells = c.bitmapCells[:0]
}

// paint fills path, whose origin is the dot at off+dot, with fg.
func (c *glyphCache) paint(gtx layout.Context, off image.Point, dot f32.Point, path clip.PathSpec, fg color.NRGBA) {
	c.paths++
	o := op.Offset(off).Push(gtx.Ops)
	t := op.Affine(f32.AffineId().Offset(dot)).Push(gtx.Ops)
	outline := clip.Outline{Path: path}.Op().Push(gtx.Ops)
	paint.ColorOp{Color: fg}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	outline.Pop()
	t.Pop()
	o.Pop()
}

// runPathCache keeps the paths of whole runs alive from one frame to the
// next.
//
// Gio caches a path's GPU data by the identity of its PathSpec, for as long
// as it is drawn every frame, so a run path is nearly free while the same
// run stays on screen (or scrolls: offsets are not part of the key). The
// shaper's own path cache is a 1000-entry LRU, which a large screen of
// distinct runs would cycle through every frame, rebuilding every path; so
// run paths are retained here instead, for as long as they are drawn.
//
// A run gets a path only when it was also drawn in the previous frame.
// Content that changes every frame (fast-scrolling or streaming output)
// would otherwise pay to build and upload a path that is used only once.
type runPathCache struct {
	shaper *text.Shaper
	// paths and seen hold this frame's entries; their prev* counterparts
	// last frame's. Entries not used for a whole frame are dropped.
	paths, prevPaths map[uint64]*runPath
	seen, prevSeen   map[uint64]struct{}
	// key is the hash of the run last passed to lookup.
	key uint64
}

type runPath struct {
	glyphs []runGlyph
	spec   clip.PathSpec
}

// runGlyph is what determines a glyph's contribution to a run path.
type runGlyph struct {
	id     text.GlyphID
	x      fixed.Int26_6
	offset fixed.Point26_6
}

var (
	runPathsMu   sync.Mutex
	idleRunPaths *runPathCache
)

// acquireRunPaths starts a frame with the run paths the last frame left,
// provided it used the same shaper. Concurrent frames get separate caches.
func acquireRunPaths(shaper *text.Shaper) *runPathCache {
	runPathsMu.Lock()
	r := idleRunPaths
	idleRunPaths = nil
	runPathsMu.Unlock()
	if r == nil || r.shaper != shaper {
		r = &runPathCache{shaper: shaper}
	}
	r.prevPaths, r.paths = r.paths, r.prevPaths
	r.prevSeen, r.seen = r.seen, r.prevSeen
	if r.paths == nil {
		r.paths = make(map[uint64]*runPath)
		r.seen = make(map[uint64]struct{})
	}
	clear(r.paths)
	clear(r.seen)
	return r
}

func releaseRunPaths(r *runPathCache) {
	if r == nil {
		return
	}
	runPathsMu.Lock()
	idleRunPaths = r
	runPathsMu.Unlock()
}

// lookup reports whether gs should be painted as one path, which path then
// returns: when its path is cached, or the run was already drawn last frame
// (or earlier in this one). Otherwise it notes the run as seen.
func (r *runPathCache) lookup(gs []text.Glyph) bool {
	r.key = hashRun(gs)
	if p, ok := r.paths[r.key]; ok && p.matches(gs) {
		return true
	}
	if p, ok := r.prevPaths[r.key]; ok && p.matches(gs) {
		return true
	}
	if _, ok := r.seen[r.key]; ok {
		return true
	}
	if _, ok := r.prevSeen[r.key]; ok {
		return true
	}
	r.seen[r.key] = struct{}{}
	return false
}

// path returns the path of the run lookup accepted, building it if needed.
func (r *runPathCache) path(shaper *text.Shaper, gs []text.Glyph) clip.PathSpec {
	p, ok := r.paths[r.key]
	if !ok || !p.matches(gs) {
		p, ok = r.prevPaths[r.key]
		if !ok || !p.matches(gs) {
			p = &runPath{glyphs: make([]runGlyph, len(gs)), spec: shaper.Shape(gs)}
			for i, g := range gs {
				p.glyphs[i] = runGlyph{id: g.ID, x: g.X - gs[0].X, offset: g.Offset}
			}
		}
		r.paths[r.key] = p
	}
	return p.spec
}

func (p *runPath) matches(gs []text.Glyph) bool {
	if len(p.glyphs) != len(gs) {
		return false
	}
	for i, g := range gs {
		if p.glyphs[i] != (runGlyph{id: g.ID, x: g.X - gs[0].X, offset: g.Offset}) {
			return false
		}
	}
	return true
}

// hashRun hashes what runGlyph holds, so equal runs at any position match.
func hashRun(gs []text.Glyph) uint64 {
	h := uint64(14695981039346656037)
	mix := func(v uint64) {
		h ^= v
		h *= 1099511628211
	}
	for _, g := range gs {
		mix(uint64(g.ID))
		mix(uint64(g.X - gs[0].X))
		mix(uint64(uint32(g.Offset.X))<<32 | uint64(uint32(g.Offset.Y)))
	}
	return h
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
