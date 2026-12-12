//go:build linux

package editorapp

/*
#cgo pkg-config: wayland-client

#include <stdlib.h>

// Declaration only; defined in attention_wayland.c.
void snv_wl_activate_token(void *display, void *surface, const char *token);
*/
import "C"

import (
	"os"
	"sync"
	"unsafe"

	gioapp "gioui.org/app"
	"gioui.org/io/system"
)

// launchToken is the xdg-activation token a launcher hands its child so the
// child's first window may take the focus. It is consumed here, before Nvim
// starts, so Nvim and the programs it runs can't inherit and reuse it.
var launchToken = takeEnv("XDG_ACTIVATION_TOKEN")

var launchActivation sync.Once

func takeEnv(name string) string {
	v := os.Getenv(name)
	os.Unsetenv(name)
	return v
}

// activateOnLaunch brings the first window to the front, like other apps
// started from a terminal or launcher. On X11 that is a _NET_ACTIVE_WINDOW
// request. Wayland only lets a window take the focus with an activation
// token from whoever launched it; without one the compositor decides.
func activateOnLaunch(win *gioapp.Window, view gioapp.ViewEvent) {
	switch e := view.(type) {
	case gioapp.X11ViewEvent:
		launchActivation.Do(func() { win.Perform(system.ActionRaise) })
	case gioapp.WaylandViewEvent:
		if e.Display == nil || e.Surface == nil {
			return
		}
		launchActivation.Do(func() {
			if launchToken == "" {
				return
			}
			token := C.CString(launchToken)
			go func() {
				defer C.free(unsafe.Pointer(token))
				C.snv_wl_activate_token(e.Display, e.Surface, token)
			}()
		})
	}
}
