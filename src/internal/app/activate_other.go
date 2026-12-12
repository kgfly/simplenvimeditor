//go:build !linux

package editorapp

import gioapp "gioui.org/app"

// activateOnLaunch is a no-op: Gio itself brings the first window to the
// front on macOS (os_macos.go) and Windows (os_windows.go).
func activateOnLaunch(*gioapp.Window, gioapp.ViewEvent) {}
