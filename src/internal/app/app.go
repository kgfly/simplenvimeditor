// Package editorapp wires together configuration, the Nvim backend process,
// the uistate protocol model, and Gio's window/event loop into a running
// editor. It is the only package that imports both gioui.org and
// nvimproc/uistate — see IMPLEMENTATION_PLAN.md §4 for why that separation
// matters (rendering never blocks on RPC, and vice versa).
package editorapp

import (
	"image"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	gioapp "gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/kgfly/SimpleNvimEditor/internal/config"
	"github.com/kgfly/SimpleNvimEditor/internal/input"
	"github.com/kgfly/SimpleNvimEditor/internal/nvimproc"
	"github.com/kgfly/SimpleNvimEditor/internal/render"
	"github.com/kgfly/SimpleNvimEditor/internal/uistate"
)

// rootTag identifies the single, whole-window input target. Later phases
// that add real widgets (cmdline, popupmenu, ...) will introduce their own
// tags; the MVP only needs one.
var rootTag = new(int)

// anyModifier is every modifier Gio can report. It is used as the Optional
// set of our key filters so that modified keypresses reach us at all: Gio
// discards events carrying modifiers outside a filter's Required|Optional
// set, and Nvim needs to see the full range ("<C-w>", "<A-x>", "<D-v>",
// and shifted glyphs like ":").
const anyModifier = key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper

// App owns everything needed to run one editor window.
type App struct {
	cfg      config.Config
	nvimArgs []string
	options  Options

	win   *gioapp.Window
	fonts render.Fonts
	state *uistate.State
	proc  *nvimproc.Process
	// procMu guards proc only for reads from background update/helper
	// goroutines; the UI goroutine owns the rest of its accesses.
	procMu sync.Mutex

	// winMu guards win, which pumpRedraw reads from its own goroutine and
	// Run replaces when a window has to be reopened.
	winMu sync.Mutex
	// nvimExited is set by pumpRedraw once Nvim is gone; runWindow then
	// closes the window from the event loop's own goroutine.
	nvimExited atomic.Bool

	cols, rows int
	focused    bool
	title      string
	view       any

	// iconColor is the dock/taskbar icon: a color, plus _<n> once Run has
	// numbered this instance within its color group.
	iconColor string
	// numberIcon says whether Run numbers this instance; see startupIcon.
	numberIcon bool
	// slot is the instance number, which :Snvimslot can change; see slotcmd.go.
	slot slotState
	// versionCheckURL and nightlyCheckURL override GitHub URLs in tests;
	// see versioncmd.go.
	versionCheckURL string
	nightlyCheckURL string
	// instanceDir overrides the per-user instance registry in tests; see update_ipc.go.
	instanceDir      string
	instanceID       string
	instanceMu       sync.Mutex
	closingForUpdate atomic.Bool
	// updating is set while :SnvimUpdate is running.
	updating atomic.Bool
	// updateKindFn and updateInstallFn are test hooks for runUpdate.
	updateKindFn    func() (updateKind, error)
	updateInstallFn func(*App, updateKind, string, string, string) error
	// titlePrefix, e.g. "re1 ", is prepended to the window title when
	// editor.title_prefix is enabled; see titlePrefix.
	titlePrefix string

	// metric is the pixel density the cached cell Metrics were measured
	// at, so a move to a differently-scaled monitor can be detected; see
	// syncMetrics.
	metric unit.Metric

	// ime mirrors just enough document state to keep the platform's
	// input method (macOS Dictation, CJK IMEs, emoji picker) alive; see
	// ime.go.
	ime imeShadow

	// mods reconstructs the held modifier set from key events, because
	// Gio's Windows backend reports it incorrectly; see
	// input.ModifierTracker.
	mods input.ModifierTracker

	// policy decides what Alt means; see input.Policy.
	policy input.Policy

	// mouseBtn remembers which button name ("left", "right", "middle")
	// was last pressed, so the corresponding Release event can reference
	// the same button. Gio clears the button from e.Buttons before
	// delivering the Release event, which makes MouseButtonFor return ""
	// and silently drops every release — leaving Nvim stuck in
	// mouse-held state.
	mouseBtn string

	// pressGrid is the grid the held button was pressed on (0 when none).
	pressGrid int

	// scrollDrag is the scrollbar the left button is holding, or nil; see
	// scrollbar.go.
	scrollDrag *scrollDrag

	// linkPress records that a modified primary-button press was consumed
	// to open a URL, so its drag/release events do not reach Nvim alone.
	linkPress bool
	openURL   func(string) error

	// hoverRow/hoverCol retain the pointer's base-grid cell so the hovered
	// URL can be resolved again after every Nvim redraw.
	hoverRow, hoverCol int
	hovering           bool

	// attention handles editor.attention_on_bell and editor.always_notify.
	attention attention
}

// Options controls how the editor window starts.
type Options struct {
	Maximized bool
	// Slot is the instance number to start in, 0 for the lowest free one;
	// Run fails if it can't be taken.
	Slot int
	// Version is shown in the macOS "About SimpleNvimEditor" panel.
	Version string
	// LaunchArgs are the original command-line arguments, used to relaunch
	// after a Windows update.
	LaunchArgs []string
}

// New creates an App that starts Nvim with the given arguments (may be empty).
func New(cfg config.Config, nvimArgs []string, options Options) *App {
	iconColor, numberIcon := startupIcon(os.Environ())
	a := &App{
		cfg:        cfg,
		nvimArgs:   append([]string(nil), nvimArgs...),
		options:    options,
		state:      uistate.New(),
		ime:        newIMEShadow(),
		policy:     cfg.Editor.InputPolicy(),
		openURL:    openExternalURL,
		iconColor:  iconColor,
		numberIcon: numberIcon,
	}
	gioapp.SetMacOptionIsMeta(a.policy.AltIsMeta)
	a.attention.enabled = cfg.Editor.AttentionOnBell
	a.attention.alwaysNotify = cfg.Editor.AlwaysNotify
	return a
}

// Run drives win's event loop until the editor is done. It blocks the
// calling goroutine, matching Gio's own convention (see gioui.org/app doc).
//
// A window that the platform closed while Nvim was still asking about
// unsaved buffers is replaced rather than accepted; see quit.
func (a *App) Run(win *gioapp.Window) error {
	stopInstances := a.startInstanceWatcher()
	defer stopInstances()
	setOpenFileWake(a.invalidate)
	defer setOpenFileWake(nil)
	setCloseRequestWake(a.invalidate)
	defer setCloseRequestWake(nil)
	setSideButtonWake(a.invalidate)
	defer setSideButtonWake(nil)

	a.fonts = render.Fonts{
		Shaper: render.NewShaper(),
		Face:   render.FontFace(a.cfg.Editor),
		Size:   unit.Sp(a.cfg.Editor.FontSize),
	}

	if a.options.Slot != 0 {
		if err := claimRequestedSlot(a.iconColor, a.numberIcon, a.options.Slot); err != nil {
			return err
		}
	}
	if a.numberIcon {
		color := a.iconColor
		var slot int
		if a.options.Slot != 0 {
			slot = a.options.Slot
			a.iconColor = slotIcon(color, slot)
		} else {
			a.iconColor, slot = claimIcon(color)
		}
		a.slot.init(color, slot)
		if a.cfg.Editor.TitlePrefix {
			a.titlePrefix = titlePrefix(color, slot)
		}
	}
	setAppIdentity(a.iconColor)
	for {
		reopen, err := a.runWindow(win)
		if !reopen {
			return err
		}
		// Re-announce the title on the replacement window.
		a.title = ""
		win = new(gioapp.Window)
	}
}

// runWindow drives one window to destruction and reports whether a
// replacement is needed.
func (a *App) runWindow(win *gioapp.Window) (bool, error) {
	a.setWindow(win)
	windowOptions := []gioapp.Option{gioapp.Size(unit.Dp(1000), unit.Dp(650))}
	if a.options.Maximized {
		windowOptions = append(windowOptions, gioapp.Maximized.Option())
	}
	win.Option(windowOptions...)

	var ops op.Ops
	closing := false
	for {
		switch e := win.Event().(type) {
		case gioapp.ViewEvent:
			a.view = e
			a.attention.setView(e)
			setWindowIcon(e, a.iconColor)
			if e.Valid() {
				// These hooks patch the native window, which has to
				// happen on the thread that owns it: on Windows that
				// means swapping the window procedure, or the class
				// icon, while its message pump is parked, not from
				// under it.
				win.Run(func() {
					installClassIcon(e, a.iconColor)
					installDropTarget(e)
					installCloseHandler(e)
					installBeepSuppressor(e)
					installSideButtons(e)
					installAppMenu(a.options.Version)
				})
				activateOnLaunch(win, e)
			}
		case gioapp.ConfigEvent:
			a.attention.setFocused(e.Config.Focused)
		case gioapp.DestroyEvent:
			return a.quit(), e.Err
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			a.layout(gtx)
			e.Frame(gtx.Ops)
		}
		if !closing && a.nvimExited.Load() {
			// allowClose first, or the close hooks installed for
			// Cmd+Q/Alt+F4 would veto this one too.
			closing = true
			allowClose()
			win.Perform(system.ActionClose)
		}
	}
}

// setWindow publishes the window pumpRedraw should drive.
func (a *App) setWindow(win *gioapp.Window) {
	a.winMu.Lock()
	a.win = win
	a.winMu.Unlock()
}

func (a *App) window() *gioapp.Window {
	a.winMu.Lock()
	defer a.winMu.Unlock()
	return a.win
}

// invalidate asks the current window for a frame. It is the wake handed to
// the desktop-open and close-request queues, both of which fire from
// threads that are not Gio's.
func (a *App) invalidate() {
	if win := a.window(); win != nil {
		win.Invalidate()
	}
}

// layout handles input for this frame, starts/resizes Nvim as needed, and
// paints the current uistate snapshot. Applying redraw batches happens on a
// separate goroutine (see pumpRedraw) so that a burst of Nvim output
// doesn't have to wait for a frame to be scheduled before it's processed.
func (a *App) layout(gtx layout.Context) {
	size := gtx.Constraints.Max
	a.syncGuiFont(a.state.GuiFont())
	a.syncMetrics(gtx)

	a.handleInput(gtx)
	a.syncSize(size)
	a.drainOpenRequests()
	a.drainCloseRequest()
	a.drainSideButtons()
	a.applySlot()

	snap := a.state.Snapshot()
	if title := windowTitle(a.titlePrefix, snap.Title); title != a.title {
		a.title = title
		if a.title != "" {
			a.win.Option(gioapp.Title(a.title))
			setWindowTitle(a.view, a.title)
		}
	}

	opts := render.FrameOptions{Hover: a.hoveredLink(snap), Scrollbars: a.scrollbars(snap)}
	if a.scrollDrag != nil {
		opts.ActiveScrollbar = a.scrollDrag.bar.GridID
	}
	render.FrameWith(gtx, a.fonts, snap, opts)
}

func (a *App) syncGuiFont(guiFont string) {
	size, ok := guiFontSize(guiFont)
	if !ok || a.fonts.Size == unit.Sp(size) {
		return
	}
	a.fonts.Size = unit.Sp(size)
	a.fonts.Metrics = render.Metrics{}
}

func guiFontSize(guiFont string) (float32, bool) {
	for i := 0; i+2 < len(guiFont); i++ {
		if guiFont[i] != ':' || (guiFont[i+1] != 'h' && guiFont[i+1] != 'H') {
			continue
		}
		start := i + 2
		end := start
		for end < len(guiFont) && ((guiFont[end] >= '0' && guiFont[end] <= '9') || guiFont[end] == '.') {
			end++
		}
		if end == start {
			continue
		}
		parsed, err := strconv.ParseFloat(guiFont[start:end], 32)
		if err == nil && parsed > 0 {
			return float32(parsed), true
		}
	}
	return 0, false
}

// syncMetrics (re-)measures the cell grid whenever the pixel density the
// window is being rendered at changes.
//
// This is what keeps text sharp across monitors. Cell size is derived from
// the shaped size of the font, and the shaper converts sp to pixels using
// gtx.Metric.PxPerSp (widget.Label calls gtx.Sp). On macOS that factor is
// the display's backingScaleFactor, which Gio re-reads on every draw, so
// dragging the window from a 2x Retina panel to a 1x external monitor
// silently halves the size of every glyph.
//
// Measuring only once therefore leaves the grid laid out for the monitor
// the window was born on: glyphs are drawn at the new scale but positioned
// on cells sized for the old one, so characters overlap or get clipped —
// the distortion that survives a maximize/minimize, because neither of
// those changes the density, only the size.
//
// Keying on Metric rather than re-measuring unconditionally keeps this off
// the hot path: shaping a 20-glyph probe every frame would be pure waste in
// the overwhelmingly common case where nothing moved.
func (a *App) syncMetrics(gtx layout.Context) {
	if a.fonts.Metrics.CellWidth != 0 && gtx.Metric == a.metric {
		return
	}
	a.metric = gtx.Metric
	a.fonts.Metrics = render.Measure(gtx, a.fonts.Shaper, a.fonts.Face, a.fonts.Size)
}

// InputFilters returns the event filters describing everything the editor
// window wants to receive. It is exported so tests can drive Gio's real
// filter-matching logic against the exact filters production uses.
//
// The Optional modifier set is load-bearing: Gio discards any key event
// whose modifiers fall outside a filter's Required|Optional set, so
// omitting it silently drops ":" (Shift-;), "<C-w>", and every other
// modified key before it ever reaches Nvim.
func InputFilters(tag event.Tag) []event.Filter {
	bigScroll := pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}
	return []event.Filter{
		key.FocusFilter{Target: tag},
		key.Filter{Focus: tag, Optional: anyModifier},
		key.Filter{Focus: tag, Name: key.NameTab, Optional: anyModifier},
		pointer.Filter{
			Target:  tag,
			Kinds:   pointer.Press | pointer.Release | pointer.Drag | pointer.Move | pointer.Leave | pointer.Scroll,
			ScrollX: bigScroll,
			ScrollY: bigScroll,
		},
		transfer.TargetFilter{Target: tag, Type: "text/uri-list"},
	}
}

// handleInput registers the whole window as one input target and forwards
// whatever key/pointer events arrive to Nvim.
func (a *App) handleInput(gtx layout.Context) {
	area := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	event.Op(gtx.Ops, rootTag)
	area.Pop()

	// Tell Gio this tag is an active text-input client so the platform
	// layer (NSTextInputClient on macOS) routes IME and voice dictation
	// through EditEvent instead of swallowing it.
	key.InputHintOp{Tag: rootTag, Hint: key.HintAny}.Add(gtx.Ops)

	if !a.focused {
		gtx.Execute(key.FocusCmd{Tag: rootTag})
	}

	filters := InputFilters(rootTag)
	for {
		e, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch ev := e.(type) {
		case key.FocusEvent:
			a.focused = ev.Focus
			// A focus change ends any composition the old handler
			// owned, so start the next one from a clean slate.
			a.ime.reset()
			// Modifier releases go to whoever has focus, so the tail
			// of an Alt-Tab never reaches us. Forget what we thought
			// was held rather than treat the next plain keypress as a
			// chord.
			a.mods.Reset()
		case key.Event:
			a.onKey(ev)
		case key.EditEvent:
			a.onEdit(ev)
		case key.SnippetEvent:
			// The platform is telling us which slice of the document
			// it wants to see; our shadow is small enough to always
			// report in full, so there is nothing to recompute.
		case key.SelectionEvent:
			a.ime.setSelection(key.Range(ev))
		case key.CompositionEvent:
			a.ime.setComposing(key.Range(ev))
		case pointer.Event:
			a.onPointer(ev)
		case transfer.DataEvent:
			a.onDrop(ev)
		}
	}

	// Report our (shadow) document state back to the platform every
	// frame. Without this the IME sees a document that never changes,
	// concludes the app ignored its edit, and cancels the composition —
	// which is exactly what made voice dictation appear to do nothing.
	a.ime.trimIfIdle()
	a.ime.sync(gtx, rootTag, a.caret(), image.Rectangle{})
}

func (a *App) onDrop(e transfer.DataEvent) {
	data := e.Open()
	if data == nil {
		return
	}
	defer data.Close()
	queueDroppedURIList(data)
}

// caret reports where Nvim's cursor is in window pixels, so macOS can place
// the dictation/candidate popup next to the text being edited rather than
// in the window's top-left corner.
func (a *App) caret() key.Caret {
	m := a.fonts.Metrics
	if m.CellWidth == 0 {
		return key.Caret{}
	}
	snap := a.state.Snapshot()
	origin, ok := render.GridOrigin(snap, snap.Cursor.GridID, m)
	if !ok {
		return key.Caret{}
	}
	x := float32(origin.X + snap.Cursor.Col*m.CellWidth)
	baseline := float32(origin.Y + snap.Cursor.Row*m.CellHeight + m.Baseline)
	return key.Caret{
		Pos:     f32.Pt(x, baseline),
		Ascent:  float32(m.Baseline),
		Descent: float32(m.CellHeight - m.Baseline),
	}
}

func (a *App) onKey(e key.Event) {
	// Track modifiers even before Nvim exists, so the held set can never
	// drift out of sync with the keyboard.
	e = a.mods.Key(e)
	if a.proc == nil {
		return
	}
	// Printable keys arrive twice on macOS: once as an EditEvent (via
	// NSTextInputClient's insertText:, which is also how Dictation and
	// IMEs deliver text) and once as this key.Event. X11 does the same.
	// Sending both would type every character twice, so text is handled
	// exclusively in onEdit and only non-text keys are encoded here.
	if a.policy.IsTextKey(e) {
		return
	}
	if s := input.EncodeKey(e); s != "" {
		a.proc.Input(s)
	}
}

// onEdit forwards text produced by an input method (macOS Dictation, CJK
// IME, emoji picker) or an ordinary printable keypress to Nvim.
//
// An EditEvent means "replace Range with Text". While a composition is in
// flight the input method revises its guess in place, so each update
// replaces the range it marked previously ("hello" -> "hello wor" ->
// "hello world"); an ordinary keypress carries an empty range and simply
// inserts. Nvim has no notion of provisional text, so a replacement is
// expressed by backspacing over the marked runes and typing the new
// version — in a single nvim_input call, so a redraw can never observe the
// half-deleted state.
//
// The rune count comes from Range rather than from tracking composition
// state, because the platform emits the EditEvent *before* the
// CompositionEvent that marks the range: on the first preedit update we
// would not yet know a composition had started.
func (a *App) onEdit(e key.EditEvent) {
	if a.proc == nil {
		return
	}

	// macOS composes Option-chords into text before it reports the key:
	// gio_onKeys calls interpretKeyEvents (which fires this EditEvent)
	// and only then emits the key.Event. So when Alt is Meta, Option-a
	// would insert "å" here AND fire <A-a> from onKey — the very
	// double-input that IsTextKey exists to prevent, just in the other
	// direction. The key path owns these chords, so drop the text.
	if a.altOwnsKeyPath() {
		return
	}

	stale := a.ime.replace(e.Range, e.Text)

	if keys := input.Backspaces(stale) + input.EncodeText(e.Text); keys != "" {
		a.proc.Input(keys)
	}
}

// altOwnsKeyPath reports whether an Alt-chord is currently being handled as
// a Meta keystroke, in which case any text the platform composed from it is
// a duplicate and must be discarded.
//
// A composition in flight is exempt: a CJK IME may legitimately hold Alt
// while committing, and the text it delivers is a real commit rather than
// an Option-glyph.
func (a *App) altOwnsKeyPath() bool {
	return a.policy.MetaHeld(a.mods.Held()) && !a.ime.composing()
}

func (a *App) onPointer(e pointer.Event) {
	if e.Kind == pointer.Leave {
		a.hovering = false
		return
	}
	if a.fonts.Metrics.CellWidth == 0 {
		return
	}
	col := int(e.Position.X) / a.fonts.Metrics.CellWidth
	row := int(e.Position.Y) / a.fonts.Metrics.CellHeight
	if e.Kind == pointer.Move {
		a.hoverRow, a.hoverCol = row, col
		a.hovering = true
	}
	if a.proc == nil {
		return
	}
	modifiers := a.mods.Modifiers(e.Modifiers)
	mods := input.ModifierPrefix(modifiers)

	// With ext_multigrid, editor content lives on grids 2+ placed via
	// win_pos, not on grid 1 (which is just chrome). Hit-test against
	// the window placements to find the correct grid and translate to
	// grid-relative coordinates so Nvim routes the event properly.
	snap := a.state.Snapshot()
	if e.Kind != pointer.Scroll && a.onScrollbarPointer(e, snap) {
		return
	}
	grid, gridRow, gridCol := 1, row, col
	if g, gr, gc, ok := uistate.HitTest(snap.Windows, row, col); ok {
		grid, gridRow, gridCol = g, gr, gc
	}
	if a.handleLinkPointer(e, modifiers, snap, grid, gridRow, gridCol) {
		return
	}

	if e.Kind == pointer.Scroll {
		if action, ok := input.ScrollDirection(e); ok {
			a.proc.InputMouse("wheel", action, mods, grid, gridRow, gridCol)
		}
		return
	}

	button := input.MouseButtonFor(e)
	action := input.MouseAction(e.Kind)

	// Gio clears the released button from e.Buttons before delivering
	// the Release event, so MouseButtonFor returns "" and the release
	// would be silently dropped. Without a release Nvim thinks the
	// button is still held, corrupting its mouse state.
	if e.Kind == pointer.Press {
		a.mouseBtn = button
		a.pressGrid = grid
	}
	if button == "" && e.Kind == pointer.Release {
		button = a.mouseBtn
	}
	if (e.Kind == pointer.Drag || e.Kind == pointer.Release) && a.pressGrid != 0 {
		grid, gridRow, gridCol = uistate.DragTarget(snap.Windows, a.pressGrid, row, col)
	}
	if e.Kind == pointer.Release {
		a.mouseBtn = ""
		a.pressGrid = 0
	}

	if button == "" || action == "" {
		return
	}
	a.proc.InputMouse(button, action, mods, grid, gridRow, gridCol)
}

// syncSize computes the grid size implied by the window's pixel size and
// either starts Nvim (first frame) or asks it to resize (later frames).
func (a *App) syncSize(size image.Point) {
	cw, ch := a.fonts.Metrics.CellWidth, a.fonts.Metrics.CellHeight
	if cw == 0 || ch == 0 {
		return
	}
	cols, rows := size.X/cw, size.Y/ch
	if a.cfg.Editor.Scrollbar {
		// Leave a column past the grid for the rightmost window's scrollbar.
		cols--
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}

	if a.proc == nil {
		a.cols, a.rows = cols, rows
		a.startNvim()
		return
	}
	if cols != a.cols || rows != a.rows {
		a.cols, a.rows = cols, rows
		a.proc.Resize(cols, rows)
	}
}

// startNvim spawns the backend process once the first frame has told us how
// big the initial grid should be, and starts the goroutine that pumps its
// redraw events into our state model.
func (a *App) startNvim() {
	proc, err := nvimproc.Spawn(a.cfg.Nvim.Command, a.cfg.Nvim.ExtraArgs, a.nvimArgs, a.cols, a.rows)
	if err != nil {
		// Nothing meaningful to render without Nvim; surfacing to stderr
		// is enough for the MVP (see IMPLEMENTATION_PLAN.md for a real
		// error-toast widget in a later phase).
		panic(err)
	}
	a.setProc(proc)
	a.installSlotCmd()
	a.installVersionCmd()
	a.installUpdateCmd()
	a.installRowViews()
	go a.pumpRedraw()
	if a.attention.enabled {
		go a.flushBells()
	}
	a.installAttention()
}

// pumpRedraw applies every `redraw` batch Nvim sends to the state model and
// asks Gio for a new frame whenever a batch ends with `flush`. It runs for
// the lifetime of the Nvim process, independent of Gio's own frame timing:
// this is what lets Nvim-driven updates (e.g. a background job printing to
// a buffer) show up without any user input to otherwise trigger a frame.
func (a *App) pumpRedraw() {
	for batch := range a.proc.Redraw {
		if a.state.Apply(batch) {
			a.invalidate()
		}
		if a.state.TakeBell() {
			a.attention.bell()
		}
	}
	// Nvim exited (e.g. :q, :qa, :wq) — have runWindow close the Gio
	// window so the event loop in Run returns. Without this, the window
	// stays open and unresponsive after Nvim is gone. The close itself
	// must not happen here: on X11 and Wayland, Window.Perform runs on the
	// calling goroutine, racing the event loop and leaving it asleep in
	// poll. Invalidate is safe from any goroutine and wakes it everywhere.
	a.nvimExited.Store(true)
	a.invalidate()
}

// quitGrace is how long Nvim gets to exit after being asked to. Overrunning
// it is taken to mean Nvim is holding a "save changes?" prompt open, which
// is a question only the user can answer — `confirm qa` does not return
// until they do.
const quitGrace = 500 * time.Millisecond

// quit asks Nvim to exit, honoring unsaved-changes prompts, and reports
// whether it is still running afterwards — i.e. whether the window the
// platform just destroyed needs to come back so the prompt can be answered.
//
// Only X11 and Wayland get this far: macOS and Windows cancel the close
// outright (see close_darwin.c and drop_windows.c), so there the prompt
// appears in the window that is already on screen.
func (a *App) quit() bool {
	if a.proc == nil {
		return false
	}
	a.proc.RequestQuit()
	select {
	case <-a.proc.Exited:
		return false
	case <-time.After(quitGrace):
		return true
	}
}
