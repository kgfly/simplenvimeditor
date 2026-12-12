// SPDX-License-Identifier: Unlicense OR MIT

package app

import "sync/atomic"

var macOptionIsMeta atomic.Bool

// SetMacOptionIsMeta makes Option a pure modifier on macOS: Option chords
// bypass AppKit's text input system and arrive only as key.Events.
//
// Without it Option is also a composing key, and its dead keys (Option-n,
// -e, -u, -i, -`) leave a pending accent that AppKit prepends to the next
// keystroke ("˜1"), even when the app treats the chord itself as <A-n>.
// A composition already in flight (CJK IME) still gets Option chords.
// It has no effect on other platforms.
func SetMacOptionIsMeta(on bool) {
	macOptionIsMeta.Store(on)
}
