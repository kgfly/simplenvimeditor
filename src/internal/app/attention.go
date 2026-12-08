package editorapp

import (
	"sync"
	"time"

	gioapp "gioui.org/app"
)

// attention turns Nvim's bell into an OS request for the user's attention
// (editor.attention_on_bell): a Dock bounce and badge on macOS, a flashing
// taskbar button on Windows, an urgent window on Linux. It only fires while
// the window is unfocused, and whatever the OS leaves behind is cleared once
// the window is focused again.
//
// With editor.always_notify, Nvim can also request attention while the window
// is focused through the simplenvim_attention() Lua function: a config uses it
// when an agent finishes somewhere the user can't see, such as another tab.
// The forced request lasts until Nvim clears it or the window is refocused.
//
// Bells arrive on pumpRedraw's goroutine while focus and the native view
// change on the window's event loop, hence the lock. The platform hooks
// (requestAttention, clearAttention) are safe to call from any goroutine.
type attention struct {
	mu           sync.Mutex
	enabled      bool
	alwaysNotify bool
	focused      bool
	raised       bool
	view         gioapp.ViewEvent
	valid        bool // view.Valid() when it was recorded
}

// setView records the native window the next request should target.
func (t *attention) setView(view gioapp.ViewEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.view = view
	t.valid = view.Valid()
	if !t.valid {
		t.raised = false
	}
}

// setFocused tracks window focus, clearing an outstanding request when the
// window becomes focused. ConfigEvents repeat the focus with every other
// change (a resize), which must not clear a request forced while focused.
func (t *attention) setFocused(focused bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	gained := focused && !t.focused
	t.focused = focused
	if gained && t.raised {
		t.raised = false
		attentionClear(t.view)
	}
}

// bell requests attention if the feature is on and the window isn't focused.
func (t *attention) bell() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.enabled || t.focused || !t.valid {
		return
	}
	t.raised = true
	attentionRequest(t.view)
}

// force raises (on) or clears a request regardless of focus; see attentionLua.
func (t *attention) force(on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.alwaysNotify || !t.valid {
		return
	}
	if on {
		t.raised = true
		attentionForce(t.view)
	} else if t.raised {
		t.raised = false
		attentionClear(t.view)
	}
}

// armed reports whether a bell arriving now would request attention.
func (t *attention) armed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.enabled && !t.focused && t.valid && !t.raised
}

// The platform hooks, as variables so tests can observe them.
var (
	attentionRequest = requestAttention
	attentionForce   = forceAttention
	attentionClear   = clearAttention
)

// attentionMethod is the RPC notification behind simplenvim_attention().
const attentionMethod = "simplenvim_attention"

// attentionLua defines simplenvim_attention(on) in Nvim, which raises (true)
// or clears (false) a forced attention request. It runs with this client's
// channel ID as its argument.
const attentionLua = `
local chan = ...
function _G.simplenvim_attention(on)
  pcall(vim.rpcnotify, chan, '` + attentionMethod + `', on and true or false)
end
`

// installAttention serves simplenvim_attention() when always_notify is on.
func (a *App) installAttention() {
	if !a.attention.alwaysNotify {
		return
	}
	_ = a.proc.HandleRequest(attentionMethod, func(on bool) { a.attention.force(on) })
	a.proc.ExecLua(attentionLua)
}

// bellFlushInterval is how often flushBells asks Nvim for held-back events.
const bellFlushInterval = 500 * time.Millisecond

// flushBells delivers bells Nvim would otherwise sit on. Nvim queues a
// :terminal bell with the other UI events and only sends it on the next
// screen update, so a lone `\a` from an agent's stop hook can wait until
// the user comes back, which defeats the point. While a bell would raise
// attention, Nvim is asked to flush every bellFlushInterval.
func (a *App) flushBells() {
	tick := time.NewTicker(bellFlushInterval)
	defer tick.Stop()
	for {
		select {
		case <-a.proc.Exited:
			return
		case <-tick.C:
			if a.attention.armed() {
				a.proc.FlushUI()
			}
		}
	}
}
