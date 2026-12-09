//go:build darwin

package editorapp

/*
#cgo CFLAGS: -x objective-c -fmodules -fobjc-arc
#cgo LDFLAGS: -framework Cocoa

// Declarations only; defined in attention_darwin.c.
void snv_request_attention(int force);
void snv_clear_attention(void);
*/
import "C"

import gioapp "gioui.org/app"

// requestAttention bounces the Dock icon until the app is activated and
// badges it. The app has a single window, so the request is application-wide.
func requestAttention(gioapp.ViewEvent) { C.snv_request_attention(0) }

// forceAttention is requestAttention even while the app is active, when
// macOS won't bounce it: the icon then hops inside its Dock tile instead.
func forceAttention(gioapp.ViewEvent) { C.snv_request_attention(1) }

// clearAttention stops the bounce or hop and removes the Dock badge.
func clearAttention(gioapp.ViewEvent) { C.snv_clear_attention() }
